package manager

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
)

// Повреждённый day-файл в /api/stats и нечитаемый raw-файл в /api/calls
// остановленного набора видны оператору (errors + unreachable), а не нулём.
func TestPhase2StatsAndCallsHistoryErrorsVisible(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "broken-hist", "servers": []string{"fs"}})
	dir := e.m.statsDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format("2006-01-02")

	if err := os.WriteFile(filepath.Join(dir, "day-"+today+".json"), []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodGet, "/api/stats?set="+id+"&period=30d", nil)
	status(t, w, http.StatusOK)
	var sr stats.Result
	if err := json.Unmarshal(w.Body.Bytes(), &sr); err != nil {
		t.Fatal(err)
	}
	if len(sr.Errors) != 1 || !strings.Contains(sr.Errors[0], "day-") {
		t.Fatalf("/api/stats скрыл битый day-файл: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), e.dir) {
		t.Fatalf("/api/stats утёк абсолютный dataDir в errors: %s", w.Body.String())
	}

	// Для /api/calls каталог вместо raw-<today>.jsonl даёт ошибку чтения даже
	// под root, не полагаясь на chmod.
	if err := os.MkdirAll(filepath.Join(dir, "raw-"+today+".jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	w = e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
	status(t, w, http.StatusOK)
	var got callsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Calls) != 0 || len(got.Unreachable) != 1 || got.Unreachable[0] != id {
		t.Fatalf("/api/calls не пометил набор недоступным: %s", w.Body.String())
	}
	// Текст ошибки чтения каталога ОС-зависим: на Windows это не "is a directory".
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "raw-") ||
		(runtime.GOOS != "windows" && !strings.Contains(got.Errors[0], "is a directory")) {
		t.Fatalf("/api/calls не вернул причину ошибки чтения: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), e.dir) {
		t.Fatalf("/api/calls утёк абсолютный dataDir в errors: %s", w.Body.String())
	}
}

// Частичный успех /api/stats: битый набор даёт errors, здоровый рядом отдаёт
// свои данные; отказ stat каталога (sets/<id> — файл, не каталог) — в errors.
func TestPhase2StatsPartialSuccessAndDirStatError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	broken := e.addSetBody(t, map[string]any{"name": "broken-part", "servers": []string{"fs"}})
	healthy := e.addSetBody(t, map[string]any{"name": "healthy-part", "servers": []string{"fs"}})

	now := time.Now()
	brokenDir := e.m.statsDir(broken)
	if err := os.MkdirAll(brokenDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brokenDir, "day-"+now.Format("2006-01-02")+".json"), []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeHistory(t, e.m.statsDir(healthy), now,
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 10, "failed": false},
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 20, "failed": true},
	)

	w := e.do(t, http.MethodGet, "/api/stats?period=30d", nil)
	status(t, w, http.StatusOK)
	var res stats.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], broken) || !strings.Contains(res.Errors[0], "day-") {
		t.Fatalf("битый набор не попал в errors: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), e.dir) {
		t.Fatalf("/api/stats утёк абсолютный dataDir в errors: %s", w.Body.String())
	}
	if res.Totals.Calls != 2 || res.Totals.Failures != 1 {
		t.Fatalf("данные здорового набора рядом с битым потеряны: %+v", res.Totals)
	}
	if len(res.Tools) != 1 || res.Tools[0].Tool != "echo" || res.Tools[0].Calls != 2 {
		t.Fatalf("разрез здорового набора: %+v", res.Tools)
	}

}

// sets/<id> — обычный файл: stat(sets/<id>/stats) даёт ENOTDIR, а не
// «каталога нет»; причина с относительным путём уходит в errors, а не в
// unreachable и не с абсолютным dataDir.
func TestPhase2StatsDirStatErrorScrubbed(t *testing.T) {
	requirePOSIX(t, "ENOTDIR (файл вместо каталога) на Windows не воспроизводится: ERROR_PATH_NOT_FOUND маппится в ENOENT")
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	statErr := e.addSetBody(t, map[string]any{"name": "file-backed", "servers": []string{"fs"}})
	setPath := filepath.Join(e.dir, "sets", statErr)
	if err := os.RemoveAll(setPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(setPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setPath, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodGet, "/api/stats?set="+statErr+"&period=7d", nil)
	status(t, w, http.StatusOK)
	var res stats.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], statErr) || !strings.Contains(res.Errors[0], "stat") {
		t.Fatalf("отказ stat каталога не попал в errors: %s", w.Body.String())
	}
	if !strings.Contains(res.Errors[0], "not a directory") {
		t.Fatalf("причина отказа stat потеряна: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), e.dir) {
		t.Fatalf("/api/stats утёк абсолютный dataDir в ошибке stat: %s", w.Body.String())
	}
	if len(res.Unreachable) != 0 || res.Totals.Calls != 0 {
		t.Fatalf("файл вместо каталога: unreachable=%v totals=%+v", res.Unreachable, res.Totals)
	}
}

// Ошибка stat с переводом строки в пути (dataDir с \n/\r) не подделывает
// запись лога: err в stats.go проходит safelog.Value.
func TestPhase2StatsLogInjectionSanitized(t *testing.T) {
	requirePOSIX(t, "перевод строки в имени каталога и ENOTDIR не воспроизводятся на Windows")
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	dir := filepath.Join(t.TempDir(), "data\nWARN forged\r")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	auth := AuthOptions{Off: true, AllowedHosts: []string{"example.com"}}
	m, err := New(Options{DataDir: dir, Version: "test", CLIPath: fakeBin, Auth: auth, Log: log})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	e := &env{m: m, dir: dir, secret: auth.ProxySecret}
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "log-inject", "servers": []string{"fs"}})
	setPath := filepath.Join(dir, "sets", id)
	if err := os.RemoveAll(setPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(setPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setPath, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/stats?set="+id+"&period=7d", nil)
	status(t, w, http.StatusOK)
	out := buf.String()
	if !strings.Contains(out, "stats: каталог истории недоступен") ||
		!strings.Contains(out, "not a directory") {
		t.Fatalf("ошибка stat не залогирована с причиной: %s", out)
	}
	if strings.Contains(out, `\n`) || strings.Contains(out, `\r`) ||
		strings.Contains(out, "\nWARN forged") {
		t.Fatalf("ошибка с управляющими символами подделала лог: %q", out)
	}
}
