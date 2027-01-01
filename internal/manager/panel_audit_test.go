package manager

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// startLocked читает поля процесса под rt.mu: без этого -race ловит гонку с
// wait/kill, которые пишут те же поля под замком.
func TestStartReadsProcStateUnderLock(t *testing.T) {
	rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "s", Port: 9100} // без активного ключа: дальше старта не идёт

	done := make(chan struct{})
	rt.mu.Lock()
	rt.procs["s"] = &process{stopping: true, done: done}
	rt.mu.Unlock()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			rt.mu.Lock()
			if p := rt.procs["s"]; p != nil {
				p.exited = !p.exited
				p.stopping = !p.stopping
				p.restarts++
			}
			rt.mu.Unlock()
		}
	}()
	var startErr error
	badStart := false
	for i := 0; i < 200; i++ {
		_, err := rt.Start(context.Background(), set, nil)
		if err == nil || !strings.Contains(err.Error(), "нет активного ключа") {
			startErr, badStart = err, true
			break
		}
	}
	close(stop)
	wg.Wait()
	if badStart {
		t.Fatalf("Start без активного ключа: %v", startErr)
	}

	rt.mu.Lock()
	delete(rt.procs, "s")
	rt.mu.Unlock()
}

// tailFile читает хвост, а не весь файл: строки после 5 МиБ на месте.
func TestTailFileReturnsLastLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "set.log")
	var b strings.Builder
	for i := 0; i < 200000; i++ {
		b.WriteString("line ")
		b.WriteString(strings.Repeat("x", 20))
		b.WriteString("\n")
	}
	b.WriteString("last-1\nlast-2\nlast-3\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tailFile(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"last-1", "last-2", "last-3"}
	if !slices.Equal(got, want) {
		t.Fatalf("хвост = %q, want %q", got, want)
	}
}

// Сбой ротации не растит старый файл дальше maxLogBytes: за потолком вывод
// теряется, ошибка видна в статусе набора, а запись не падает.
func TestLogWriterKeepsFileOnRotateFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcprig.log")
	f, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &ring{}
	w := &logWriter{file: f, path: path, ring: r}
	// Каталог на месте .log.1: rename не пройдёт.
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}

	chunk := []byte(strings.Repeat("x", 1<<20) + "\n")
	for i := 0; i < 6; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("запись %d: %v", i, err)
		}
	}
	if r.lastError() == "" {
		t.Fatal("ошибка ротации не запомнена")
	}
	if w.file == nil {
		t.Fatal("дескриптор лога потерян")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxLogBytes {
		t.Fatalf("файл после сбоя ротации %d байт, больше потолка %d", info.Size(), maxLogBytes)
	}
	// Файл сохранил всё, что в него попало до потолка: 4 строки.
	lines, err := tailFile(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 4 {
		t.Fatalf("в файле %d строк, ждали 4: записанное до сбоя потеряно", len(lines))
	}
}

// Сбой открытия после успешного rename не зацикливает ротацию и не растит
// старый дескриптор (.log.1) дальше потолка: строки сверх него теряются, а
// открытие повторяется после ещё maxLogBytes вывода; восстановленное открытие
// возвращает запись в новый файл.
func TestLogWriterRetriesAfterOpenFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcprig.log")
	f, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := &logWriter{file: f, path: path, ring: &ring{}}

	origOpen := openLog
	opens := 0
	openLog = func(string) (*os.File, error) {
		opens++
		return nil, syscall.EMFILE
	}
	t.Cleanup(func() { openLog = origOpen })

	chunk := []byte(strings.Repeat("x", 1<<20) + "\n")
	// Пятая запись переваливает за потолок: rename проходит, open — нет.
	for i := 0; i < 5; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("запись %d: %v", i, err)
		}
	}
	if opens != 1 {
		t.Fatalf("попыток открытия = %d, ждали 1", opens)
	}
	if msg := w.ring.lastError(); !strings.Contains(msg, "не удалось открыть новый лог") {
		t.Fatalf("ошибка статуса = %q", msg)
	}
	if w.file != f {
		t.Fatal("дескриптор подменён: файл не открылся, старый fd остаётся")
	}

	// Старый fd переехал в .log.1 и стоит на потолке: строка, которая
	// перевалила за maxLogBytes, потеряна.
	info, err := os.Stat(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(4 * len(chunk)); info.Size() != want {
		t.Fatalf(".log.1 = %d байт, ждали %d (потолок старого fd)", info.Size(), want)
	}

	grew := []byte("после сбоя открытия\n")
	if _, err := w.Write(grew); err != nil {
		t.Fatal(err)
	}
	if opens != 1 {
		t.Fatalf("маленькая запись дёрнула rotate: попыток открытия %d", opens)
	}
	info, err = os.Stat(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(4 * len(chunk)); info.Size() != want {
		t.Fatalf(".log.1 = %d байт после сбоя, ждали %d: старый fd не растёт", info.Size(), want)
	}

	// Открытие восстановилось: попытка на следующем пороге проходит.
	openLog = func(p string) (*os.File, error) {
		opens++
		return origOpen(p)
	}
	for i := 0; i < 5; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("запись после восстановления %d: %v", i, err)
		}
	}
	if opens != 2 {
		t.Fatalf("попыток открытия после восстановления = %d, ждали 2", opens)
	}
	if w.file == f {
		t.Fatal("после успешной ротации остался старый дескриптор")
	}
	if w.size >= maxLogBytes {
		t.Fatalf("размер после ротации = %d, ждали меньше %d", w.size, maxLogBytes)
	}
	if msg := w.ring.lastError(); msg != "" {
		t.Fatalf("ошибка статуса не снята: %q", msg)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("новый .log не создан: %v", err)
	}
	if info.Size() != w.size {
		t.Fatalf("новый .log = %d байт, счётчик = %d", info.Size(), w.size)
	}
}

// Повторные сбои открытия не дают старому дескриптору расти без потолка:
// каждая попытка оставляет .log.1 на той же отметке, а вывод за потолком
// теряется.
func TestLogWriterCapsLogOnRepeatedOpenFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcprig.log")
	f, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &ring{}
	w := &logWriter{file: f, path: path, ring: r}

	origOpen := openLog
	openLog = func(string) (*os.File, error) { return nil, syscall.EMFILE }
	t.Cleanup(func() { openLog = origOpen })

	chunk := []byte(strings.Repeat("x", 1<<20) + "\n")
	for i := 0; i < 50; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("запись %d: %v", i, err)
		}
	}
	info, err := os.Stat(path + ".1")
	if err != nil {
		t.Fatalf(".log.1 не создан: %v", err)
	}
	if info.Size() > maxLogBytes {
		t.Fatalf(".log.1 = %d байт, больше потолка %d: старый fd растёт без предела", info.Size(), maxLogBytes)
	}
	if msg := r.lastError(); !strings.Contains(msg, "не удалось открыть новый лог") {
		t.Fatalf("ошибка статуса = %q", msg)
	}
}

// Правка работающего набора на занятый порт — 409, набор продолжает работать.
func TestSetUpdateBusyPortKeepsSetRunning(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	busy := freePort(t)
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(busy)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", busy, err)
	}
	defer ln.Close()

	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"port": busy})
	status(t, w, http.StatusConflict)
	if !e.m.rt.status(e.m.store.Set(id)).Running {
		t.Fatal("набор остановлен отбитой правкой")
	}
}

// gc сессий вызывается тикером здоровья и убирает истёкшие.
func TestSessionStoreGCRemovesExpired(t *testing.T) {
	s, err := newSessionStore()
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.items["old"] = session{user: "u", expires: time.Now().Add(-time.Minute)}
	s.items["new"] = session{user: "u", expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()

	s.gc()

	s.mu.Lock()
	_, old := s.items["old"]
	_, fresh := s.items["new"]
	s.mu.Unlock()
	if old {
		t.Fatal("истёкшая сессия не убрана")
	}
	if !fresh {
		t.Fatal("живая сессия убрана")
	}
}

// get проверяет подпись, существование и срок сессии: чужая подпись, мусор,
// неизвестный id и истёкшая запись отклоняются, истёкшая удаляется.
func TestSessionStoreGet(t *testing.T) {
	s, err := newSessionStore()
	if err != nil {
		t.Fatal(err)
	}
	valid := s.create("alice")
	if sess, ok := s.get(valid); !ok || sess.user != "alice" {
		t.Fatalf("валидная сессия: %+v ok=%v", sess, ok)
	}
	v, sig, _ := strings.Cut(valid, ".")
	last := "B"
	if strings.HasSuffix(sig, "B") {
		last = "A"
	}
	tamperedSig := v + "." + sig[:len(sig)-1] + last
	unknown := "no-such-id." + s.sign("no-such-id")
	expired := s.create("bob")
	expV, _, _ := strings.Cut(expired, ".")
	s.mu.Lock()
	s.items[expV] = session{user: "bob", expires: time.Now().Add(-time.Minute)}
	s.mu.Unlock()
	dropped := s.create("carol")
	s.destroy(dropped)

	for _, tc := range []struct{ name, cookie string }{
		{"чужая подпись", tamperedSig},
		{"без подписи", v},
		{"неизвестная сессия", unknown},
		{"истёкшая", expired},
		{"уничтоженная", dropped},
	} {
		if sess, ok := s.get(tc.cookie); ok || sess.user != "" {
			t.Errorf("%s: get вернул %+v ok=%v", tc.name, sess, ok)
		}
	}
	s.mu.Lock()
	_, kept := s.items[expV]
	s.mu.Unlock()
	if kept {
		t.Fatal("истёкшая сессия осталась в store после get")
	}
}

// Сессию просмотра в работе close не закрывает: рефкаунт держит её до release.
func TestBrowseCloseWaitsForRefs(t *testing.T) {
	b := newBrowser(nil, "test", "", nil)
	b.items["x"] = &browseSession{view: &browseView{ID: "x"}, used: time.Now()}
	s, err := b.lookup("x")
	if err != nil {
		t.Fatal(err)
	}
	if s.refs != 1 {
		t.Fatalf("refs = %d", s.refs)
	}
	if !b.close("x") {
		t.Fatal("close не нашёл сессию")
	}
	if !s.closing {
		t.Fatal("сессия не помечена закрываемой")
	}
	if _, ok := b.items["x"]; ok {
		t.Fatal("сессия осталась в карте")
	}
	// Пока refs не отпущены, sweep её не трогает.
	b.items["y"] = &browseSession{view: &browseView{ID: "y"}, used: time.Now().Add(-2 * browseTTL), refs: 1}
	b.sweep()
	if _, ok := b.items["y"]; !ok {
		t.Fatal("sweep закрыл сессию в работе")
	}
}

// Конфиг набора пишется атомарно и только владельцу: в servers.json лежит ключ.
func TestSetConfigIsOwnerOnly(t *testing.T) {
	requirePOSIX(t, "права 0600 не отражаются в Mode Windows")
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	info, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("servers.json = %o, ожидалось 600", perm)
	}
}

// Отзыв последнего действующего ключа останавливает набор и говорит об этом в
// ответе; отзыв одного из нескольких набор не трогает, если новый список
// ключей доставлен (POSIX reload). Там, где reload без перезапуска не
// поддерживается (Windows/SIGHUP), список не доставлен — набор обязан
// остановиться, чтобы отозванный ключ не продолжил работать.
func TestLastKeyRevokeStopsSet(t *testing.T) {
	testLastKeyRevokeStopsSet(t, reloadUnsupportedReason() != "")
}

// Симулирует Windows-ветку на любой ОС через шов reloadUnsupportedReason.
func TestLastKeyRevokeStopsSetReloadUnsupported(t *testing.T) {
	prev := reloadUnsupportedReason
	reloadUnsupportedReason = func() string {
		return "перезагрузка без перезапуска не поддерживается на Windows — перезапустите набор"
	}
	t.Cleanup(func() { reloadUnsupportedReason = prev })
	testLastKeyRevokeStopsSet(t, true)
}

func testLastKeyRevokeStopsSet(t *testing.T, reloadUnsupported bool) {
	t.Helper()
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	second := issueExtraKey(t, e, id)
	remaining, revoked := activeKeyTokens(t, e.m.store.Set(id), second)

	w := e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+second, nil)
	p6RequireCodeNoBody(t, w, http.StatusOK)
	got := decode[struct {
		Stopped     bool   `json:"stopped"`
		ActiveKeys  int    `json:"activeKeys"`
		ReloadError string `json:"reloadError"`
	}](t, w)
	if reloadUnsupported {
		if !got.Stopped || got.ActiveKeys != 1 || got.ReloadError == "" {
			t.Fatalf("отзыв одного из двух ключей без reload: stopped=%v activeKeys=%d reloadError=%v", got.Stopped, got.ActiveKeys, got.ReloadError != "")
		}
		current := e.m.store.Set(id)
		if e.m.rt.status(current).Running {
			t.Fatal("набор работает, хотя новый список ключей не доставлен")
		}
		if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
			t.Fatal("servers.json на диске не содержит оставшийся ключ без отозванного")
		}
		active := registry.ActiveTokens(current.Keys)
		if len(active) != 1 || active[0] != remaining {
			t.Fatalf("активных ключей в реестре = %d, ожидался один оставшийся", len(active))
		}
	} else {
		if got.Stopped || got.ActiveKeys != 1 {
			t.Fatalf("отзыв одного из двух ключей: stopped=%v activeKeys=%d", got.Stopped, got.ActiveKeys)
		}
		if got.ReloadError != "" {
			t.Fatalf("отзыв одного из двух ключей: неожиданный reloadError=%v", got.ReloadError != "")
		}
		if !e.m.rt.status(e.m.store.Set(id)).Running {
			t.Fatal("набор остановлен, хотя действующий ключ остался")
		}
	}

	last := e.m.store.Set(id).Keys[0].ID
	w = e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+last, nil)
	p6RequireCodeNoBody(t, w, http.StatusOK)
	got = decode[struct {
		Stopped     bool   `json:"stopped"`
		ActiveKeys  int    `json:"activeKeys"`
		ReloadError string `json:"reloadError"`
	}](t, w)
	if !got.Stopped || got.ActiveKeys != 0 {
		t.Fatalf("отзыв последнего ключа: stopped=%v activeKeys=%d", got.Stopped, got.ActiveKeys)
	}
	if e.m.rt.status(e.m.store.Set(id)).Running {
		t.Fatal("набор работает без активного ключа")
	}
	// Запись stopped — чтобы boot не поднял набор, которому нечем служить.
	if got := e.m.store.Set(id); got == nil || got.LastState != "stopped" {
		t.Fatalf("после отзыва последнего ключа lastState = %+v, ждали stopped", got)
	}
}
