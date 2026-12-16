package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
)

// Раунд 4: ошибка чтения reload.request или записи reload.status попадает в
// res.Err и reload.status без абсолютного пути каталога, а в журнале остаётся
// полная причина с путём.
func TestPhase2ReloadNonceAndStatusErrorsHideDataDir(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "servers.json")
	writeServers(t, cfgPath, `{"servers":[]}`)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := mcpserver.New(cfg, "test", nil)
	defer mgr.Close()

	// reload.request — каталог: os.ReadFile даёт PathError с абсолютным путём.
	if err := os.Mkdir(filepath.Join(dir, "reload.request"), 0o700); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	res := reloadOnce(mgr, nil, cfgPath, log)
	if strings.Contains(res.Err, dir) {
		t.Fatalf("res.Err содержит абсолютный каталог: %q", res.Err)
	}
	// Текст ошибки чтения каталога ОС-зависим: на Windows это не "is a directory".
	if !strings.Contains(res.Err, "reload.request не прочитан") ||
		(runtime.GOOS != "windows" && !strings.Contains(res.Err, "is a directory")) {
		t.Fatalf("res.Err потерял причину: %q", res.Err)
	}
	ack, err := os.ReadFile(filepath.Join(dir, "reload.status"))
	if err != nil {
		t.Fatalf("reload.status: %v", err)
	}
	if strings.Contains(string(ack), dir) {
		t.Fatalf("reload.status содержит абсолютный каталог: %s", ack)
	}
	var written struct {
		Nonce string `json:"nonce"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(ack, &written); err != nil || written.Nonce != "" ||
		strings.Contains(written.Error, dir) || !strings.Contains(written.Error, "reload.request не прочитан") {
		t.Fatalf("ack без метки потерял причину или раскрыл путь: %s, %v", ack, err)
	}
	logged := buf.String()
	if !logHasPath(logged, dir) || !strings.Contains(logged, "reload.request не прочитан") {
		t.Fatalf("в журнале нет полной причины с путём: %s", logged)
	}

	// reload.status — каталог: ошибка записи тоже не должна нести абсолютный путь.
	if err := os.Remove(filepath.Join(dir, "reload.request")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "reload.status")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "reload.status"), 0o700); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	res = reloadOnce(mgr, nil, cfgPath, log)
	if strings.Contains(res.Err, dir) {
		t.Fatalf("res.Err при сбое записи reload.status содержит каталог: %q", res.Err)
	}
	if !strings.Contains(res.Err, "reload.status не записан") || !strings.Contains(res.Err, "reload.status:") {
		t.Fatalf("res.Err потерял причину записи reload.status: %q", res.Err)
	}
	logged = buf.String()
	if !logHasPath(logged, filepath.Join(dir, "reload.status")) {
		t.Fatalf("в журнале нет полного пути reload.status: %s", logged)
	}
}

// logHasPath учитывает экранирование обратных слэшей в текстовом журнале slog.
func logHasPath(logged, path string) bool {
	return strings.Contains(logged, path) ||
		strings.Contains(logged, strings.ReplaceAll(path, `\`, `\\`))
}
