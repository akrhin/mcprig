package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

// Фаза 2, п.3: отказ отложенного автоперезапуска обновляет p.err в статусе и
// передаёт причину в событие set.restart_failed, а не оставляет «перезапуск N/5».
func TestPhase2AutoRestartFailureUpdatesStatusAndWebhook(t *testing.T) {
	h := newHook(t, 0)
	rt := quietRuntime(t)
	set := &registry.Set{ID: "crash", Notify: &registry.Notify{Webhook: h.srv.URL}}
	// К моменту перезапуска у набора отозвали ключ: startLocked откажет до spawn.
	rt.reload = func(string) (*registry.Set, []registry.Server) { return set, nil }

	crashWait(t, rt, set, 3, 0)
	bodies := h.want(t, 2)
	var ev notifyEvent
	if err := json.Unmarshal([]byte(bodies[1]), &ev); err != nil {
		t.Fatalf("тело события: %v", err)
	}
	if ev.Event != "set.restart_failed" || !strings.Contains(ev.Error, "нет активного ключа") {
		t.Fatalf("событие отказа перезапуска без причины: %+v", ev)
	}
	st := rt.status(set)
	if !strings.Contains(st.Error, "перезапуск не удался") || !strings.Contains(st.Error, "нет активного ключа") {
		t.Fatalf("статус после отказа перезапуска: %+v", st)
	}
}

// Фаза 2, п.4: повреждённый reload.status отличается от отсутствующего: причина
// чтения попадает в ошибку таймаута Reload, а не выглядит молчанием процесса.
func TestPhase2ReloadCorruptStatusReportsReadError(t *testing.T) {
	dir := t.TempDir()
	if _, err := readReloadStatusErr(filepath.Join(dir, "absent.status")); !os.IsNotExist(err) {
		t.Fatalf("отсутствующий файл: err = %v", err)
	}
	corrupt := filepath.Join(dir, "corrupt.status")
	if err := os.WriteFile(corrupt, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReloadStatusErr(corrupt); err == nil {
		t.Fatal("битый JSON должен возвращать ошибку разбора")
	}

	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "s", Port: 19991, Token: "k"}
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	rt.mu.Lock()
	rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: make(chan struct{})}
	rt.mu.Unlock()

	statusPath := ReloadStatusPath(dir, set.ID)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := rt.Reload(context.Background(), set, nil)
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !strings.Contains(out.Error, "не подтвердил перезагрузку") || !strings.Contains(out.Error, "не удалось прочитать reload.status") {
		t.Fatalf("out.Error = %q, ждали таймаут с причиной чтения reload.status", out.Error)
	}
}

// Фаза 2, п.5: сбой очистки карантина в pruneLock (инструменты, скиллы, битое
// тело servers.json) виден в журнале Warn, а не проглатывается через _ =.
func TestPhase2PruneLockLogsCorruptLock(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	writeCorrupt := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	body := []byte(`{"servers":[{"name":"a"}]}`)

	t.Run("tools", func(t *testing.T) {
		dir := t.TempDir()
		writeCorrupt(t, toollock.Path(dir, "s"))
		buf.Reset()
		if _, err := WriteSetConfig(dir, "s", body); err != nil {
			t.Fatalf("WriteSetConfig: %v", err)
		}
		if !strings.Contains(buf.String(), "карантин инструментов не очищен") {
			t.Fatalf("в журнале нет Warn о неочищенном карантине инструментов: %s", buf.String())
		}
	})
	t.Run("skills", func(t *testing.T) {
		dir := t.TempDir()
		writeCorrupt(t, toollock.SkillsPath(dir, "s"))
		buf.Reset()
		if _, err := WriteSetConfig(dir, "s", body); err != nil {
			t.Fatalf("WriteSetConfig: %v", err)
		}
		if !strings.Contains(buf.String(), "карантин скиллов не очищен") {
			t.Fatalf("в журнале нет Warn о неочищенном карантине скиллов: %s", buf.String())
		}
	})
	t.Run("broken body", func(t *testing.T) {
		dir := t.TempDir()
		buf.Reset()
		if _, err := WriteSetConfig(dir, "s", []byte("{broken")); err != nil {
			t.Fatalf("WriteSetConfig: %v", err)
		}
		if !strings.Contains(buf.String(), "карантин не очищен: конфигурация набора не разобрана") {
			t.Fatalf("в журнале нет Warn о неразобранной конфигурации: %s", buf.String())
		}
	})
}

// Arbiter 6: валидный reload.status с пустой меткой и ошибкой (CLI не прочитал
// reload.request) даёт причину в ответе супервизора, а не только таймаут.
func TestPhase2ReloadEmptyNonceErrorReported(t *testing.T) {
	dir := t.TempDir()
	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "s", Port: 19992, Token: "k"}
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	rt.mu.Lock()
	rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: make(chan struct{})}
	rt.mu.Unlock()

	statusPath := ReloadStatusPath(dir, set.ID)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte(`{"generation":1,"error":"reload.request не прочитан: invalid character 'b'"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := rt.Reload(context.Background(), set, nil)
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !strings.Contains(out.Error, "не подтвердил перезагрузку") || !strings.Contains(out.Error, "reload.request не прочитан") {
		t.Fatalf("out.Error = %q, ждали причину ответа без метки", out.Error)
	}
}
