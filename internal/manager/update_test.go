package manager

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/selfupdate"
)

// newUpdateEnv собирает менеджер для тестов самообновления: auth выключен,
// данные во временном каталоге, лог в никуда.
func newUpdateEnv(t *testing.T, o Options) *Manager {
	t.Helper()
	if o.DataDir == "" {
		o.DataDir = t.TempDir()
	}
	if o.Version == "" {
		o.Version = "0.9.5"
	}
	o.CLIPath = fakeBin
	o.Auth = AuthOptions{Off: true, AllowedHosts: []string{"example.com"}}
	o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	m, err := New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	return m
}

// updateDo шлёт запрос в менеджер без тела.
func updateDo(t *testing.T, m *Manager, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// decodeUpdate разбирает тело ответа в состояние панели.
func decodeUpdate(t *testing.T, w *httptest.ResponseRecorder) updateStatus {
	t.Helper()
	var st updateStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("разбор ответа %q: %v", w.Body.String(), err)
	}
	return st
}

// staleBody — состояние «проверки ещё не было»: checkedAt и error не должны
// появляться в ответе вовсе.
func staleBody(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	body := w.Body.String()
	for _, key := range []string{`"checkedAt"`, `"error"`} {
		if strings.Contains(body, key) {
			t.Fatalf("до первой проверки в ответе не должно быть %s: %s", key, body)
		}
	}
}

// ghStub — заглушка GitHub API: релиз, архив сборки и checksums.txt.
type ghStub struct {
	srv     *httptest.Server
	tag     string
	archive []byte
	sums    []byte
	// gate блокирует отдачу архива, пока тест его не закроет.
	gate chan struct{}
}

// archiveName — имя архива, которое ждёт selfupdate для этой платформы.
func archiveName() string {
	return "mcprig_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
}

// makeArchive собирает tar.gz с единственной записью mcprig.
func makeArchive(t *testing.T, data string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "mcprig", Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write([]byte(data)); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

// newGHStub поднимает заглушку с релизом tag и сборкой binary.
func newGHStub(t *testing.T, tag, binary string) *ghStub {
	t.Helper()
	g := &ghStub{tag: tag, archive: makeArchive(t, binary)}
	sum := sha256.Sum256(g.archive)
	g.sums = []byte(fmt.Sprintf("%x  %s\n", sum, archiveName()))
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *ghStub) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/repos/"+selfupdate.DefaultRepo+"/releases/latest":
		if g.tag == "" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		rel := map[string]any{
			"tag_name":   g.tag,
			"prerelease": false,
			"draft":      false,
			"body":       "заметки",
			"assets": []map[string]string{
				{"name": archiveName(), "browser_download_url": g.srv.URL + "/dl/" + archiveName()},
				{"name": "checksums.txt", "browser_download_url": g.srv.URL + "/dl/checksums.txt"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rel)
	case r.URL.Path == "/dl/checksums.txt":
		_, _ = w.Write(g.sums)
	case r.URL.Path == "/dl/"+archiveName():
		if g.gate != nil {
			<-g.gate
		}
		_, _ = w.Write(g.archive)
	default:
		http.NotFound(w, r)
	}
}

// stubReExec подменяет exec: тест не должен заменять собственный процесс.
// path возвращает файл, который получил exec; done закрывается на первом
// вызове.
func stubReExec(m *Manager) (path func() string, done chan struct{}) {
	var mu sync.Mutex
	var got string
	done = make(chan struct{})
	var once sync.Once
	m.reExec = func(p string) error {
		mu.Lock()
		got = p
		mu.Unlock()
		once.Do(func() { close(done) })
		return nil
	}
	path = func() string {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
	return path, done
}

func waitFor(t *testing.T, done chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("не дождались: %s", what)
	}
}

func TestUpdateStatusBeforeCheck(t *testing.T) {
	m := newUpdateEnv(t, Options{})
	w := updateDo(t, m, http.MethodGet, "/api/update")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/update = %d, тело %s", w.Code, w.Body)
	}
	st := decodeUpdate(t, w)
	if st.Current != "0.9.5" || st.Mode != "notify" || st.Available || st.Applying {
		t.Fatalf("состояние до проверки: %+v", st)
	}
	staleBody(t, w)
}

func TestUpdateCheck(t *testing.T) {
	g := newGHStub(t, "v9.9.9", "NEW")
	m := newUpdateEnv(t, Options{UpdateCheck: 24 * time.Hour, UpdateAPI: g.srv.URL})

	w := updateDo(t, m, http.MethodPost, "/api/update/check")
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/update/check = %d, тело %s", w.Code, w.Body)
	}
	st := decodeUpdate(t, w)
	if !st.Available || st.Latest != "9.9.9" {
		t.Fatalf("ожидался доступный релиз 9.9.9: %+v", st)
	}
	if _, err := time.Parse(time.RFC3339, st.CheckedAt); err != nil {
		t.Fatalf("checkedAt не RFC3339: %q", st.CheckedAt)
	}
	if st.Error != "" {
		t.Fatalf("неожиданная ошибка: %q", st.Error)
	}
}

func TestUpdateCheckFailure(t *testing.T) {
	g := newGHStub(t, "", "")
	m := newUpdateEnv(t, Options{UpdateCheck: 24 * time.Hour, UpdateAPI: g.srv.URL})

	w := updateDo(t, m, http.MethodPost, "/api/update/check")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("POST /api/update/check при ошибке GitHub = %d, ожидалось 502", w.Code)
	}
	st := decodeUpdate(t, w)
	if st.Error == "" {
		t.Fatalf("ошибка не попала в поле error: %s", w.Body)
	}
	if st.Available {
		t.Fatalf("при ошибке доступности быть не может: %+v", st)
	}
}

func TestUpdateApplyNoRelease(t *testing.T) {
	m := newUpdateEnv(t, Options{})
	w := updateDo(t, m, http.MethodPost, "/api/update/apply")
	if w.Code != http.StatusConflict {
		t.Fatalf("POST /api/update/apply без релиза = %d, ожидалось 409", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if body["error"] != "обновлений нет" {
		t.Fatalf("текст ошибки: %q", body["error"])
	}
}

func TestUpdateApply(t *testing.T) {
	g := newGHStub(t, "v9.9.9", "NEW-BINARY")
	m := newUpdateEnv(t, Options{UpdateCheck: 24 * time.Hour, UpdateAPI: g.srv.URL})

	target := filepath.Join(t.TempDir(), "mcprig")
	if err := os.WriteFile(target, []byte("OLD"), 0o644); err != nil {
		t.Fatalf("стартовый файл: %v", err)
	}
	m.updateTarget = func() (string, error) { return target, nil }
	execPath, done := stubReExec(m)

	if w := updateDo(t, m, http.MethodPost, "/api/update/check"); w.Code != http.StatusOK {
		t.Fatalf("проверка = %d, тело %s", w.Code, w.Body)
	}

	w := updateDo(t, m, http.MethodPost, "/api/update/apply")
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/update/apply = %d, тело %s", w.Code, w.Body)
	}
	var started map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if started["status"] != "applying" || started["latest"] != "9.9.9" {
		t.Fatalf("ответ на запуск установки: %s", w.Body)
	}

	waitFor(t, done, "reExec после установки")
	if got := execPath(); got != target {
		t.Fatalf("exec получил %q, ожидалась цель установки %q", got, target)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("чтение цели: %v", err)
	}
	if string(got) != "NEW-BINARY" {
		t.Fatalf("цель не заменена: %q", got)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat цели: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("режим цели %o, ожидалось 755", info.Mode().Perm())
	}

	// Панель узнаёт об успехе через обычный статус: флаг снят, ошибки нет.
	sw := updateDo(t, m, http.MethodGet, "/api/update")
	st := decodeUpdate(t, sw)
	if st.Applying || st.Error != "" {
		t.Fatalf("состояние после установки: %+v", st)
	}
}

func TestUpdateApplyAlreadyRunning(t *testing.T) {
	g := newGHStub(t, "v9.9.9", "NEW")
	g.gate = make(chan struct{})
	m := newUpdateEnv(t, Options{UpdateCheck: 24 * time.Hour, UpdateAPI: g.srv.URL})

	target := filepath.Join(t.TempDir(), "mcprig")
	m.updateTarget = func() (string, error) { return target, nil }
	execPath, done := stubReExec(m)

	if w := updateDo(t, m, http.MethodPost, "/api/update/check"); w.Code != http.StatusOK {
		t.Fatalf("проверка = %d, тело %s", w.Code, w.Body)
	}
	if w := updateDo(t, m, http.MethodPost, "/api/update/apply"); w.Code != http.StatusOK {
		t.Fatalf("первая установка = %d, тело %s", w.Code, w.Body)
	}
	w := updateDo(t, m, http.MethodPost, "/api/update/apply")
	if w.Code != http.StatusConflict {
		t.Fatalf("вторая установка = %d, ожидалось 409", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if body["error"] != "обновление уже идёт" {
		t.Fatalf("текст ошибки: %q", body["error"])
	}

	close(g.gate)
	waitFor(t, done, "reExec после разблокировки архива")
	if got := execPath(); got != target {
		t.Fatalf("exec получил %q, ожидалась цель установки %q", got, target)
	}
}

func TestUpdateLoopOnceAuto(t *testing.T) {
	g := newGHStub(t, "v9.9.9", "AUTO")
	m := newUpdateEnv(t, Options{UpdateCheck: time.Hour, UpdateMode: "auto", UpdateAPI: g.srv.URL})

	target := filepath.Join(t.TempDir(), "mcprig")
	m.updateTarget = func() (string, error) { return target, nil }
	execPath, done := stubReExec(m)

	m.loopOnce(m.ctx)
	waitFor(t, done, "reExec из updateLoop в режиме auto")
	if got := execPath(); got != target {
		t.Fatalf("exec получил %q, ожидалась цель установки %q", got, target)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("чтение цели: %v", err)
	}
	if string(got) != "AUTO" {
		t.Fatalf("цель не заменена: %q", got)
	}
	if st := m.updateStatus(); st.Applying || !st.Available {
		t.Fatalf("состояние после auto-установки: %+v", st)
	}
}

func TestUpdateEnvParsing(t *testing.T) {
	t.Setenv("MCPRIG_UPDATE_CHECK", "off")
	t.Setenv("MCPRIG_UPDATE_MODE", "auto")
	t.Setenv("MCPRIG_UPDATE_REPO", "owner/repo")
	t.Setenv("MCPRIG_UPDATE_TOKEN", "tok")
	o := FromEnv("0.9.5")
	if o.UpdateCheck != 0 || o.UpdateMode != "auto" || o.UpdateRepo != "owner/repo" || o.UpdateToken != "tok" {
		t.Fatalf("разбор MCPRIG_UPDATE_*: %+v", o)
	}

	t.Setenv("MCPRIG_UPDATE_CHECK", "12h")
	t.Setenv("MCPRIG_UPDATE_MODE", "чепуха")
	o = FromEnv("0.9.5")
	if o.UpdateCheck != 12*time.Hour || o.UpdateMode != "notify" {
		t.Fatalf("разбор периода и неизвестного режима: %+v", o)
	}

	t.Setenv("MCPRIG_UPDATE_CHECK", "неразборчиво")
	t.Setenv("MCPRIG_UPDATE_REPO", "")
	o = FromEnv("0.9.5")
	if o.UpdateCheck != 24*time.Hour || o.UpdateRepo != selfupdate.DefaultRepo {
		t.Fatalf("неразборчивый период и репозиторий по умолчанию: %+v", o)
	}
}
