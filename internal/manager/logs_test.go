package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSetLogsTailFromFile: логи берутся из файла набора, а не из кольца в
// памяти (после рестарта панели кольцо пустое, файл — нет).
func TestSetLogsTailFromFile(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "logs", "fake")
	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт: %v", err)
	}
	defer e.m.rt.Stop(set)

	// Кольцо чистим: строка обязана прийти из файла.
	r := e.m.rt.ring(id)
	r.mu.Lock()
	r.lines, r.partial = nil, ""
	r.mu.Unlock()

	deadline := time.Now().Add(5 * time.Second)
	for {
		w := e.do(t, http.MethodGet, "/api/sets/"+id+"/logs?lines=5", nil)
		status(t, w, http.StatusOK)
		if strings.Contains(w.Body.String(), "fakeset слушает") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("в логах нет хвоста файла: %s", w.Body.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Унаследованный от lazy-mcp файл лога переезжает в mcprig.log при старте
// набора: хвост не пропадает из панели.
func TestSetLogMigratesInheritedFile(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "mig", "fake")
	dir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "lazy-mcp.log")
	if err := os.WriteFile(old, []byte("хвост из lazy-mcp\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт: %v", err)
	}
	defer e.m.rt.Stop(set)

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("lazy-mcp.log остался: %v", err)
	}
	logs, lerr := e.m.rt.Logs(id, 500)
	if lerr != nil {
		t.Fatalf("журнал набора: %v", lerr)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "хвост из lazy-mcp") {
		t.Fatalf("унаследованный хвост потерян: %v", logs)
	}
}

// Существующий mcprig.log миграция не затирает: старый файл остаётся на месте.
func TestLogMigrationKeepsExistingFile(t *testing.T) {
	dir := t.TempDir()
	setDir := filepath.Join(dir, "sets", "main")
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(setDir, "lazy-mcp.log")
	next := filepath.Join(setDir, "mcprig.log")
	if err := os.WriteFile(old, []byte("старый\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("новый\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	migrateLog(nil, dir, "main")

	if b, err := os.ReadFile(next); err != nil || string(b) != "новый\n" {
		t.Fatalf("mcprig.log затёрт: %q, %v", b, err)
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != "старый\n" {
		t.Fatalf("lazy-mcp.log пропал: %q, %v", b, err)
	}
}

// TestLogWriterRotatesBySize: долгоживущий набор не растёт без предела —
// .log переезжает в .log.1 при 5 МиБ.
func TestLogWriterRotatesBySize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcprig.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	w := &logWriter{file: f, path: path, ring: &ring{}}
	chunk := []byte(strings.Repeat("x", 1<<20) + "\n")
	for i := 0; i < 6; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	w.file.Close()

	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("нет .log.1 после 6 МиБ: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxLogBytes {
		t.Fatalf("текущий лог %d байт, больше %d", info.Size(), maxLogBytes)
	}
}

// TestServerLogsShowProcessOutput: панель отдаёт то, что процесс сервера
// напечатал в stderr, — до этого диалог лога сервера всегда показывал 0 строк.
func TestServerLogsShowProcessOutput(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "sl", "fake")
	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт: %v", err)
	}

	// Так же, как это делает процесс набора: serverlogs/<имя>.log в каталоге набора.
	path := ServerLogPath(e.dir, id, "fake")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("первая строка\nвывод процесса: готов\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/fake/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Logs []string `json:"logs"`
	}](t, w).Logs
	if len(got) != 2 || got[1] != "вывод процесса: готов" {
		t.Fatalf("лог сервера = %q", got)
	}

	// Остановка хвост не стирает: вывод упавшего запуска объясняет падение, и
	// кнопка «перезапустить» не должна уничтожать единственную улику.
	e.m.rt.Stop(set)
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/fake/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	if after := decode[struct {
		Logs []string `json:"logs"`
	}](t, w).Logs; len(after) != 2 {
		t.Fatalf("после остановки вывод пропал: %q", after)
	}

	// А новый запуск начинает файл заново — с метки и без строк прошлого.
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("повторный старт: %v", err)
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/fake/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	if again := decode[struct {
		Logs []string `json:"logs"`
	}](t, w).Logs; len(again) != 0 {
		t.Fatalf("новый запуск оставил строки прошлого: %q", again)
	}
}

// Секрет из env сервера — в том числе подставленный из ${VAR} — не уходит в
// ответ логов сервера: панель отдаёт этот текст в браузер.
func TestServerLogsMaskSetSecrets(t *testing.T) {
	const secret = "log-audit-secret-value"
	t.Setenv("AUDIT_LOG_REF", secret)
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leaky", "transport": "stdio", "command": []string{"/bin/true"},
		"env": map[string]string{"API_TOKEN": "${AUDIT_LOG_REF}"},
	})
	status(t, w, http.StatusCreated)
	id := e.addSet(t, "mask", "leaky")

	path := ServerLogPath(e.dir, id, "leaky")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("запуск\nkey="+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/leaky/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("секрет утёк в логи сервера")
	}
	if !strings.Contains(w.Body.String(), "***") {
		t.Fatal("нет маски в логах")
	}
}

// Инвентарь лога — все серверы набора: ключ одного виден в хвосте другого.
func TestServerLogsMaskAllSetSecrets(t *testing.T) {
	const first, second = "first-server-secret-value", "second-server-secret-value"
	t.Setenv("AUDIT_ONE_REF", first)
	t.Setenv("AUDIT_TWO_REF", second)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "one", map[string]string{"API_TOKEN": "${AUDIT_ONE_REF}"})
	e.addServerWithEnv(t, "two", map[string]string{"API_TOKEN": "${AUDIT_TWO_REF}"})
	id := e.addSet(t, "mask", "one", "two")

	path := ServerLogPath(e.dir, id, "one")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("one="+first+" two="+second+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/one/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	for _, secret := range []string{first, second} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("секрет другого сервера набора утёк в лог")
		}
	}
	if !strings.Contains(w.Body.String(), "***") {
		t.Fatal("нет маски в логе сервера")
	}
}

// Поле error в ответе лога набора — такой же свободный текст, как строки.
func TestSetLogsMaskErrorSecret(t *testing.T) {
	const secret = "mcprig.log"
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "leaky", map[string]string{"API_TOKEN": secret})
	id := e.addSet(t, "mask", "leaky")
	// Каталог на месте файла: EISDIR повторяет путь с именем файла.
	if err := os.MkdirAll(LogPath(e.dir, id), 0o700); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("разбор ответа: %v", err)
	}
	msg, _ := body["error"].(string)
	if msg == "" {
		t.Fatalf("отказ чтения лога не попал в ответ: %s", w.Body)
	}
	if strings.Contains(msg, secret) {
		t.Fatal("секрет утёк в поле error")
	}
	if !strings.Contains(msg, "***") {
		t.Fatal("нет маски в поле error")
	}
}

// TestServerLogsReportReadFailure: отказ чтения хвоста виден в ответе, иначе
// пустой список не отличить от «сервер ничего не писал».
func TestServerLogsReportReadFailure(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "slf", "fake")
	// Каталог на месте файла: чтение падает с EISDIR, а не с «нет файла».
	path := ServerLogPath(e.dir, id, "fake")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/fake/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	body := decode[struct {
		Logs  []string `json:"logs"`
		Error string   `json:"error"`
	}](t, w)
	if body.Error == "" {
		t.Fatalf("отказ чтения хвоста не попал в ответ: %+v", body)
	}
	if strings.Contains(body.Error, e.dir) {
		t.Fatalf("в ответ ушёл абсолютный путь каталога данных: %q", body.Error)
	}
}

// TestSetLogsReportReadFailure: отказ чтения лога набора виден в ответе, иначе
// пустой список не отличить от «набор ничего не писал».
func TestSetLogsReportReadFailure(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "slf", "fake")
	// Каталог на месте файла: чтение падает с EISDIR, а не с «нет файла».
	if err := os.MkdirAll(LogPath(e.dir, id), 0o700); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("разбор ответа: %v", err)
	}
	if _, ok := body["logs"].([]any); !ok {
		t.Fatalf("logs = %#v, ждали массив", body["logs"])
	}
	msg, _ := body["error"].(string)
	if msg == "" {
		t.Fatalf("отказ чтения лога не попал в ответ: %s", w.Body)
	}
	if strings.Contains(msg, e.dir) {
		t.Fatalf("в ответ ушёл абсолютный путь каталога данных: %q", msg)
	}
}

// TestMentionsMatchesWholeWord: строки лога набора попадают в лог сервера
// только по имени целиком — «fake» не должен ловить «fake2».
func TestMentionsMatchesWholeWord(t *testing.T) {
	cases := []struct {
		line, name string
		want       bool
	}{
		{"получен вызов сервера fake", "fake", true},
		{"получен вызов сервера fake2", "fake", false},
		{"fake: старт", "fake", true},
		{"сбой в fake-сервис", "fake", false},
	}
	for _, c := range cases {
		if got := mentions(c.line, c.name); got != c.want {
			t.Fatalf("mentions(%q, %q) = %v, ждали %v", c.line, c.name, got, c.want)
		}
	}
}

// tailFile отбрасывает первую строку окна: она прочитана с середины файла и
// целой строкой лога не является.
func TestTailFileDropsPartialFirstLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	lines := []string{"HEAD-" + strings.Repeat("x", 40000)}
	for i := 0; i < 4; i++ {
		lines = append(lines, "строка-"+strconv.Itoa(i)+strings.Repeat("y", 10000))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := tailFile(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != lines[3] || got[1] != lines[4] {
		t.Fatalf("хвост = %q", got)
	}
	if strings.Contains(strings.Join(got, ""), "HEAD-") {
		t.Fatal("в хвост попала обрезанная первая строка")
	}
}

// Лог набора тоже маскируется: ключ сервера попадает в общий лог процесса.
func TestSetLogsMaskSetSecrets(t *testing.T) {
	const secret = "set-log-audit-secret-value"
	t.Setenv("AUDIT_SET_LOG_REF", secret)
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leaky", "transport": "stdio", "command": []string{"/bin/true"},
		"env": map[string]string{"API_TOKEN": "${AUDIT_SET_LOG_REF}"},
	})
	status(t, w, http.StatusCreated)
	id := e.addSet(t, "mask", "leaky")

	path := LogPath(e.dir, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("запуск\nkey="+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/logs?lines=10", nil)
	status(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("секрет утёк в лог набора")
	}
	if !strings.Contains(w.Body.String(), "***") {
		t.Fatal("нет маски в логе набора")
	}
}

// TestSetLogsShapeEmpty: набор ещё не писал лога — ответ {logs:[]}, а не
// {logs:null}: контракт обещает массив.
func TestSetLogsShapeEmpty(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "empty", "fake")

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/logs", nil)
	status(t, w, http.StatusOK)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("разбор ответа: %v", err)
	}
	if _, ok := body["logs"].([]any); !ok {
		t.Fatalf("logs = %#v, ждали массив", body["logs"])
	}
	if logs := body["logs"].([]any); len(logs) != 0 {
		t.Fatalf("logs = %#v, ждали пустой массив", logs)
	}
}
