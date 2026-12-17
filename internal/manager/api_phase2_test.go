package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
)

// Лимит занятых browse-сессий через API — 409 Conflict, а не 502 Bad Gateway
// и не успешный ответ.
func TestPhase2BrowseOpenAllBusyReturns409(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	busySess := browsePhase2Session(t, nil, nil)
	var connects atomic.Int32
	prev := browseConnect
	browseConnect = func(context.Context, string, *Secrets, string, []*registry.Set, *config.Server) (*mcp.ClientSession, error) {
		connects.Add(1)
		return browsePhase2Session(t, nil, nil), nil
	}
	t.Cleanup(func() { browseConnect = prev })

	base := time.Now().Add(-time.Hour)
	for i := 0; i < browseMax; i++ {
		id := strings.Repeat("b", 15) + string(rune('0'+i))
		e.m.browse.items[id] = &browseSession{
			view:   &browseView{ID: id},
			sess:   busySess,
			used:   base.Add(time.Duration(i) * time.Minute),
			server: "alpha",
			refs:   1,
		}
	}

	w := e.do(t, http.MethodPost, "/api/browse", map[string]any{"server": "alpha"})
	status(t, w, http.StatusConflict)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, errBrowseLimit.Error()) {
		t.Fatalf("error = %q, ждали текст лимита browse-сессий", msg)
	}
	if got := connects.Load(); got != 0 {
		t.Fatalf("409 при 8 занятых поднимал upstream-сессию: connects=%d", got)
	}
}

// Фаза 2, п.1: сбой удаления каталога набора не маскируется ответом {"ok":true}:
// реестр уже изменён, поэтому ответ явно сообщает о частичном успехе и причине.
func TestPhase2SetDeleteReportsCleanupFailure(t *testing.T) {
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(setDir, "servers.json"), []byte(`{"transport":{"authToken":"tok"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	old := removeSetDir
	removedPath := setDir
	removeSetDir = func(string) error {
		// Ошибка с абсолютным путём каталога данных, как от os.RemoveAll/PathError.
		return &os.PathError{Op: "remove", Path: removedPath, Err: errors.New("permission denied")}
	}
	t.Cleanup(func() { removeSetDir = old })

	w := e.do(t, http.MethodDelete, "/api/sets/"+id, nil)
	status(t, w, http.StatusInternalServerError)
	got := decode[map[string]any](t, w)
	if got["ok"] == true || got["partial"] != true {
		t.Fatalf("ожидался partial без ok:true: %v", got)
	}
	msg, _ := got["error"].(string)
	if !strings.Contains(msg, "permission denied") || !strings.Contains(msg, "bearer-ключ") || !strings.Contains(msg, "sets/"+id) {
		t.Fatalf("причина в error = %q", msg)
	}
	if strings.Contains(msg, e.dir) {
		t.Fatalf("в error для клиента утёк абсолютный путь dataDir: %q", msg)
	}
	cleanup, _ := got["cleanupError"].(string)
	if !strings.Contains(cleanup, "permission denied") || strings.Contains(cleanup, e.dir) {
		t.Fatalf("cleanupError = %q", cleanup)
	}
	if !logHasPath(buf.String(), e.dir) || !strings.Contains(buf.String(), "permission denied") {
		t.Fatalf("в журнале потерян полный путь/причина: %s", buf.String())
	}
	if e.m.store.Set(id) != nil {
		t.Fatal("строка набора осталась в реестре")
	}
}

// Фаза 2, п.2: нечитаемый mcprig.log не выглядит пустым логом сервера ни в
// Runtime.ServerLogs, ни в ответе /api/sets/<id>/servers/<name>/logs.
func TestPhase2ServerLogsReportsSetLogReadError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "s", "alpha")
	// Каталог вместо файла: ReadAt возвращает EISDIR и под root.
	if err := os.MkdirAll(LogPath(e.dir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	// Лог сервера читается: строки всё равно возвращаются вместе с ошибкой
	// лога набора (частичный ответ, а не пустой лог).
	if err := os.MkdirAll(filepath.Dir(ServerLogPath(e.dir, id, "alpha")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ServerLogPath(e.dir, id, "alpha"), []byte("alpha: server line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	logs, err := e.m.rt.ServerLogs(id, "alpha", 50)
	if err == nil || !strings.Contains(err.Error(), "лог набора") {
		t.Fatalf("ServerLogs err = %v, ждали ошибку лога набора", err)
	}
	if len(logs) == 0 || logs[len(logs)-1] != "alpha: server line" {
		t.Fatalf("читаемые строки лога сервера потеряны: %v", logs)
	}
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/alpha/logs", nil)
	status(t, w, http.StatusOK)
	body := decode[map[string]any](t, w)
	if msg, _ := body["error"].(string); !strings.Contains(msg, "лог набора") {
		t.Fatalf("error в ответе API = %q, тело: %s", msg, w.Body.String())
	}
	if lines, _ := body["logs"].([]any); len(lines) == 0 || lines[len(lines)-1] != "alpha: server line" {
		t.Fatalf("logs в ответе API потеряны: %v", body["logs"])
	}

	// Обе ошибки чтения объединяются, а не теряют одну из причин.
	if err := os.Remove(ServerLogPath(e.dir, id, "alpha")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ServerLogPath(e.dir, id, "alpha"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = e.m.rt.ServerLogs(id, "alpha", 50)
	if err == nil || !strings.Contains(err.Error(), "лог набора") || !strings.Contains(err.Error(), "лог сервера") {
		t.Fatalf("объединённая ошибка = %v", err)
	}
}

// Фаза 2, п.6: валидация /api/env остаётся 400, сбой диска — 500 с записью в
// журнал; частичное удаление (OpenBao удалён, env.json не записан) явно помечено.
func TestPhase2EnvStorageErrorsReturn500AndLog(t *testing.T) {
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))

	status(t, e.do(t, http.MethodPut, "/api/env/GOOD", map[string]any{"value": "x", "store": "bogus"}), http.StatusBadRequest)
	status(t, e.do(t, http.MethodPut, "/api/env/GOOD", map[string]any{"value": "x", "store": "openbao"}), http.StatusBadRequest)
	status(t, e.do(t, http.MethodDelete, "/api/env/GOOD?store=bogus", nil), http.StatusBadRequest)
	// Маршрут отбивает кривое имя как 404; проверка в самом handler-е отдаёт 400.
	for _, call := range []func(*request) error{e.m.apiEnvPut, e.m.apiEnvDelete} {
		req := httptest.NewRequest(http.MethodPut, "/api/env/1BAD", strings.NewReader(`{"value":"x"}`))
		err := call(&request{w: httptest.NewRecorder(), r: req, args: []string{"1BAD"}})
		var he *httpError
		if !errors.As(err, &he) || he.status != http.StatusBadRequest {
			t.Fatalf("невалидное имя: err = %v, ждали 400", err)
		}
	}

	envPath := filepath.Join(e.dir, "env.json")
	if err := e.m.sec.local.set("SEED", "1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(envPath); err != nil {
		t.Fatal(err)
	}
	// Каталог вместо env.json: атомарный rename не заменит каталог и под root.
	if err := os.Mkdir(envPath, 0o700); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	w := e.do(t, http.MethodPut, "/api/env/GOOD", map[string]any{"value": "x"})
	status(t, w, http.StatusInternalServerError)
	body := w.Body.String()
	if !strings.Contains(body, "не удалось сохранить секрет GOOD") || !strings.Contains(body, "env.json") || !strings.Contains(body, "rename") {
		t.Fatalf("тело ответа = %s", body)
	}
	if strings.Contains(body, e.dir) {
		t.Fatalf("в теле 500 утёк абсолютный путь dataDir: %s", body)
	}
	if !strings.Contains(buf.String(), "ERROR") || !strings.Contains(buf.String(), "не удалось сохранить секрет GOOD") || !logHasPath(buf.String(), e.dir) {
		t.Fatalf("в журнале нет полной ошибки сохранения: %s", buf.String())
	}

	// DELETE без OpenBao: сбой записи env.json — обычный 500 без partial.
	buf.Reset()
	w = e.do(t, http.MethodDelete, "/api/env/SEED", nil)
	status(t, w, http.StatusInternalServerError)
	got := decode[map[string]any](t, w)
	if _, has := got["partial"]; has || got["removed"] == true {
		t.Fatalf("не-partial DELETE помечен partial: %v", got)
	}
	msg, _ := got["error"].(string)
	if !strings.Contains(msg, "не удалось удалить секрет SEED") || !strings.Contains(msg, "env.json") || strings.Contains(msg, e.dir) {
		t.Fatalf("DELETE error = %q", msg)
	}
	if !strings.Contains(buf.String(), "ERROR") || !strings.Contains(buf.String(), "не удалось удалить секрет SEED") || !logHasPath(buf.String(), e.dir) {
		t.Fatalf("в журнале нет полной ошибки удаления: %s", buf.String())
	}
}

// Paladin 3: ошибка durability после rename (Committed) — файл и память уже
// изменены; API отвечает явным partial/durability, не утверждая, что диск не
// изменён.
func TestPhase2EnvCommittedDurabilityKeepsMemoryAndDisk(t *testing.T) {
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	prev := writeAtomic
	writeAtomic = func(path string, body []byte) error {
		if err := atomicfile.WriteNoSync(path, body); err != nil {
			return err
		}
		return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
	}
	t.Cleanup(func() { writeAtomic = prev })

	w := e.do(t, http.MethodPut, "/api/env/FOO", map[string]any{"value": "new", "store": "local"})
	status(t, w, http.StatusInternalServerError)
	got := decode[map[string]any](t, w)
	if got["partial"] != true || got["set"] != true || got["source"] != "file" {
		t.Fatalf("PUT durability ответ = %v", got)
	}
	if msg, _ := got["error"].(string); !strings.Contains(msg, "durability") || !strings.Contains(msg, "записан") || strings.Contains(msg, "не удалось сохранить") {
		t.Fatalf("PUT error = %q", msg)
	}
	if dup, _ := got["durabilityError"].(string); !strings.Contains(dup, "injected") {
		t.Fatalf("durabilityError = %q", dup)
	}
	if disk, err := os.ReadFile(filepath.Join(e.dir, "env.json")); err != nil || !strings.Contains(string(disk), `"FOO": "new"`) {
		t.Fatalf("env.json на диске: %s, %v", disk, err)
	}
	if v, ok := e.m.sec.local.get("FOO"); !ok || v != "new" {
		t.Fatalf("in-memory value = %q, %v", v, ok)
	}
	if v, src := e.m.sec.Get("FOO"); v != "new" || src != sourceFile {
		t.Fatalf("Get(FOO) = %q, %q", v, src)
	}

	buf.Reset()
	w = e.do(t, http.MethodDelete, "/api/env/FOO", nil)
	status(t, w, http.StatusInternalServerError)
	got = decode[map[string]any](t, w)
	if got["partial"] != true || got["removed"] != true || got["source"] != "file" {
		t.Fatalf("DELETE durability ответ = %v", got)
	}
	if msg, _ := got["error"].(string); !strings.Contains(msg, "durability") || !strings.Contains(msg, "удалён") || strings.Contains(msg, "не удалось удалить") {
		t.Fatalf("DELETE error = %q", msg)
	}
	if _, ok := e.m.sec.local.get("FOO"); ok {
		t.Fatal("in-memory значение не удалено после committed DELETE")
	}
	if disk, err := os.ReadFile(filepath.Join(e.dir, "env.json")); err != nil || strings.Contains(string(disk), "FOO") {
		t.Fatalf("env.json после DELETE: %s, %v", disk, err)
	}
	if v, _ := e.m.sec.Get("FOO"); v != "" {
		t.Fatalf("Get(FOO) после DELETE = %q", v)
	}
}

func TestPhase2EnvDeletePartialFailure(t *testing.T) {
	fake := &fakeBao{values: map[string]string{"FOO": "remote"}}
	srv := newFakeBaoServer(t, fake)
	t.Setenv("BAO_ADDR", srv)
	t.Setenv("BAO_TOKEN", "t")
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	if err := e.m.sec.local.set("FOO", "file"); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(e.dir, "env.json")
	if err := os.Remove(envPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(envPath, 0o700); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodDelete, "/api/env/FOO", nil)
	status(t, w, http.StatusInternalServerError)
	got := decode[map[string]any](t, w)
	if got["partial"] != true || got["source"] != "openbao" || got["removed"] != true {
		t.Fatalf("состояние частичного удаления = %v", got)
	}
	if _, ok := fake.values["FOO"]; ok {
		t.Fatal("копия в OpenBao должна была удалиться до сбоя файла")
	}
	if msg, _ := got["error"].(string); !strings.Contains(msg, "удалён частично") || strings.Contains(msg, e.dir) {
		t.Fatalf("error частичного удаления = %q", msg)
	}
	if !strings.Contains(buf.String(), "секрет удалён частично") || !logHasPath(buf.String(), e.dir) {
		t.Fatalf("в журнале нет полной ошибки частичного удаления: %s", buf.String())
	}
}
