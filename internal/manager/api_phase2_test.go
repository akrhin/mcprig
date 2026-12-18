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

// Причина отказа rename при существующем каталоге на месте файла:
// Unix пишет "file exists", Windows — "Access is denied."
func hasRenameCause(s string) bool {
	return strings.Contains(s, "exists") || strings.Contains(s, "Access is denied")
}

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
	if !strings.Contains(body, "не удалось сохранить секрет GOOD: "+shortValueRedacted) {
		t.Fatalf("тело ответа без generic-причины: %s", body)
	}
	for _, leak := range []string{e.dir, "rename", "env.json", "exists", "e***ists", "ki***"} {
		if strings.Contains(body, leak) {
			t.Fatalf("в теле 500 короткий секрет вернул сырые детали %q: %s", leak, body)
		}
	}
	logged := buf.String()
	if !strings.Contains(logged, "ERROR") || !strings.Contains(logged, "секрет не сохранён") ||
		!strings.Contains(logged, "name=GOOD") || !strings.Contains(logged, "status=500") ||
		!strings.Contains(logged, shortValueRedacted) {
		t.Fatalf("в журнале нет generic-ошибки сохранения: %s", logged)
	}
	for _, leak := range []string{e.dir, "rename", "env.json", "exists", "e***ists", "ki***"} {
		if strings.Contains(logged, leak) {
			t.Fatalf("в журнале короткий секрет вернул сырые детали %q: %s", leak, logged)
		}
	}

	// DELETE без OpenBao: сбой записи env.json — обычный 500 без partial;
	// значение «1» короче 8 байт, поэтому детали заменены generic-причиной.
	buf.Reset()
	w = e.do(t, http.MethodDelete, "/api/env/SEED", nil)
	status(t, w, http.StatusInternalServerError)
	got := decode[map[string]any](t, w)
	if _, has := got["partial"]; has || got["removed"] == true {
		t.Fatalf("не-partial DELETE помечен partial: %v", got)
	}
	msg, _ := got["error"].(string)
	if !strings.Contains(msg, "не удалось удалить секрет SEED: "+shortValueRedacted) {
		t.Fatalf("DELETE error = %q, ждали generic", msg)
	}
	for _, leak := range []string{e.dir, "rename", "env.json", "exists", "e***ists", "ki***"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("в DELETE error короткий секрет вернул сырые детали %q: %q", leak, msg)
		}
	}
	logged = buf.String()
	if !strings.Contains(logged, "ERROR") || !strings.Contains(logged, "секрет не удалён") ||
		!strings.Contains(logged, "name=SEED") || !strings.Contains(logged, "status=500") ||
		!strings.Contains(logged, shortValueRedacted) {
		t.Fatalf("в журнале нет generic-ошибки удаления: %s", logged)
	}
	for _, leak := range []string{e.dir, "rename", "env.json", "exists", "e***ists", "ki***"} {
		if strings.Contains(logged, leak) {
			t.Fatalf("в журнале DELETE короткий секрет вернул сырые детали %q: %s", leak, logged)
		}
	}
}

// Длинное значение (>=8 байт) сохраняет полный путь/причину в журнале и
// относительную причину в теле ответа — generic включается только для коротких.
func TestPhase2EnvStorageErrorsLongValueKeepsContext(t *testing.T) {
	const secret = "long-secret-value"
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))

	envPath := filepath.Join(e.dir, "env.json")
	if err := os.Remove(envPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(envPath, 0o700); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	w := e.do(t, http.MethodPut, "/api/env/LONG", map[string]any{"value": secret})
	status(t, w, http.StatusInternalServerError)
	body := w.Body.String()
	if strings.Contains(body, e.dir) || strings.Contains(body, secret) || strings.Contains(body, shortValueRedacted) ||
		!strings.Contains(body, "не удалось сохранить секрет LONG") ||
		!strings.Contains(body, "rename") || !strings.Contains(body, "env.json") || !hasRenameCause(body) {
		t.Fatalf("тело ответа для длинного секрета потеряло контекст: %s", body)
	}
	logged := buf.String()
	if !strings.Contains(logged, "ERROR") || !strings.Contains(logged, "не удалось сохранить секрет LONG") ||
		!logHasPath(logged, e.dir) || strings.Contains(logged, secret) || strings.Contains(logged, shortValueRedacted) ||
		!strings.Contains(logged, "rename") || !strings.Contains(logged, "env.json") || !hasRenameCause(logged) {
		t.Fatalf("журнал для длинного секрета потерял контекст: %s", logged)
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
	if msg, _ := got["error"].(string); !strings.Contains(msg, "durability") || !strings.Contains(msg, "записан") ||
		!strings.Contains(msg, shortValueRedacted) || strings.Contains(msg, "не удалось сохранить") ||
		strings.Contains(msg, "injected") || strings.Contains(msg, "fsync") || strings.Contains(msg, e.dir) {
		t.Fatalf("PUT error = %q", msg)
	}
	if dup, _ := got["durabilityError"].(string); dup != shortValueRedacted {
		t.Fatalf("durabilityError = %q, ждали generic", dup)
	}
	logged := buf.String()
	if !strings.Contains(logged, "секрет сохранён, но durability не подтверждена") ||
		!strings.Contains(logged, "name=FOO") || !strings.Contains(logged, "source=file") ||
		!strings.Contains(logged, shortValueRedacted) || strings.Contains(logged, "injected") ||
		strings.Contains(logged, "fsync") || strings.Contains(logged, e.dir) {
		t.Fatalf("лог PUT durability = %q", logged)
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
	if msg, _ := got["error"].(string); !strings.Contains(msg, "durability") || !strings.Contains(msg, "удалён") ||
		!strings.Contains(msg, shortValueRedacted) || strings.Contains(msg, "не удалось удалить") ||
		strings.Contains(msg, "injected") || strings.Contains(msg, e.dir) {
		t.Fatalf("DELETE error = %q", msg)
	}
	if dup, _ := got["durabilityError"].(string); dup != shortValueRedacted {
		t.Fatalf("DELETE durabilityError = %q, ждали generic", dup)
	}
	logged = buf.String()
	if !strings.Contains(logged, "секрет удалён, но durability не подтверждена") ||
		!strings.Contains(logged, "name=FOO") || !strings.Contains(logged, "source=file") ||
		!strings.Contains(logged, shortValueRedacted) || strings.Contains(logged, "injected") ||
		strings.Contains(logged, "fsync") || strings.Contains(logged, e.dir) {
		t.Fatalf("лог DELETE durability = %q", logged)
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
	for _, tc := range []struct {
		name, value string
		short       bool
	}{
		{"short", "remote", true},
		{"long", "remote-secret-value", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeBao{values: map[string]string{"FOO": tc.value}}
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
			msg, _ := got["error"].(string)
			logged := buf.String()
			if strings.Contains(msg, e.dir) || strings.Contains(logged, tc.value) {
				t.Fatalf("значение/путь утекли: error=%q log=%q", msg, logged)
			}
			if !strings.Contains(msg, "удалён частично") || !strings.Contains(logged, "секрет удалён частично") ||
				!strings.Contains(logged, "name=FOO") || !strings.Contains(logged, "source=openbao") {
				t.Fatalf("нет структурированной причины: error=%q log=%q", msg, logged)
			}
			if tc.short {
				if !strings.Contains(msg, shortValueRedacted) || !strings.Contains(logged, shortValueRedacted) {
					t.Fatalf("нет generic-причины: error=%q log=%q", msg, logged)
				}
				for _, ch := range []string{msg, logged} {
					for _, leak := range []string{e.dir, "rename", "env.json", "exists", "WARN forged", "OpenBao"} {
						if strings.Contains(ch, leak) {
							t.Fatalf("короткое значение вернуло сырые детали %q: %q", leak, ch)
						}
					}
				}
			} else {
				if !logHasPath(logged, e.dir) || !strings.Contains(msg, "rename") || !strings.Contains(msg, "env.json") ||
					!hasRenameCause(msg) || !strings.Contains(logged, "rename") ||
					!strings.Contains(logged, "env.json") || !hasRenameCause(logged) {
					t.Fatalf("длинное значение потеряло контекст: error=%q log=%q", msg, logged)
				}
				if strings.Contains(msg, shortValueRedacted) || strings.Contains(logged, shortValueRedacted) {
					t.Fatalf("длинное значение получило generic: error=%q log=%q", msg, logged)
				}
			}
		})
	}
}
