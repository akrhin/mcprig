package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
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

// shortenReloadBudget укорачивает ожидание ack в тестах через var-шов
// reloadBudget: без него каждый тест таймаута спит три секунды.
func shortenReloadBudget(t *testing.T, d time.Duration) {
	t.Helper()
	old := reloadBudget
	reloadBudget = d
	t.Cleanup(func() { reloadBudget = old })
}

// reloadBudget по умолчанию — три секунды: ожидание ack reload не должно
// незаметно стать нулевым, а шов shortenReloadBudget обязан вернуть прежнее.
func TestReloadBudgetDefault(t *testing.T) {
	if reloadBudget != 3*time.Second {
		t.Fatalf("reloadBudget = %s, want 3s", reloadBudget)
	}
	t.Run("seam restores default", func(t *testing.T) {
		shortenReloadBudget(t, 50*time.Millisecond)
		if reloadBudget != 50*time.Millisecond {
			t.Fatalf("после shortenReloadBudget reloadBudget = %s, want 50ms", reloadBudget)
		}
	})
	if reloadBudget != 3*time.Second {
		t.Fatalf("после cleanup shortenReloadBudget reloadBudget = %s, want 3s", reloadBudget)
	}
}

// Фаза 2, п.4: повреждённый reload.status отличается от отсутствующего: причина
// чтения попадает в ошибку таймаута Reload, а не выглядит молчанием процесса.
func TestPhase2ReloadCorruptStatusReportsReadError(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	shortenReloadBudget(t, 100*time.Millisecond)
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
	cmd := sleepCmd(t)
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
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	shortenReloadBudget(t, 100*time.Millisecond)
	dir := t.TempDir()
	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "s", Port: 19992, Token: "k"}
	cmd := sleepCmd(t)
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

// Раунд 6 CodeQL: пути reload/status с id набора проверены safepath.Join,
// пустой reload.request отвергается до atomicfile.Write.
func TestPhase2RuntimeReloadPathsRejectTraversal(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"../escape", "a/b", ".", "..", ""} {
		if got := ReloadRequestPath(dir, id); got != "" {
			t.Fatalf("ReloadRequestPath(%q) = %q, ждали пустой путь", id, got)
		}
		if got := ReloadStatusPath(dir, id); got != "" {
			t.Fatalf("ReloadStatusPath(%q) = %q, ждали пустой путь", id, got)
		}
		if got := RuntimeStatusPath(dir, id); got != "" {
			t.Fatalf("RuntimeStatusPath(%q) = %q, ждали пустой путь", id, got)
		}
	}
	if err := writeReloadRequest("", "nonce"); err == nil || !strings.Contains(err.Error(), "пустой путь") {
		t.Fatalf("writeReloadRequest с пустым путём: %v, ждали ошибку про пустой путь", err)
	}
}

// Раунд 6 CodeQL: управляющие символы в ошибке/идентификаторе не попадают
// сырым переводом строки в значения журнала (перехват slog в буфер).
func TestPhase2RuntimeReloadLogsStripControlChars(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	t.Run("servers.json durability", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, log)
		set := &registry.Set{ID: "s", Port: 19993, Token: "k"}
		rt.mu.Lock()
		rt.procs[set.ID] = &process{}
		rt.mu.Unlock()
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if strings.HasSuffix(path, "servers.json") {
				return &atomicfile.CommittedError{Err: errors.New("injected\nFAKE")}
			}
			return errors.New("stop\nFAKE")
		}
		t.Cleanup(func() { writeAtomic = prev })
		out, err := rt.Reload(context.Background(), set, nil)
		if err != nil {
			t.Fatalf("после коммита ошибка reload.request должна быть исходом, а не ошибкой: %v", err)
		}
		if len(out.RestartNeeded) != 1 || out.RestartNeeded[0] != "process" ||
			!strings.Contains(out.Error, "конфигурация набора записана, но перезагрузка не применена") ||
			!strings.Contains(out.Error, "не удалось записать запрос перезагрузки") {
			t.Fatalf("committed_not_applied исход = %+v", out)
		}
		logged := buf.String()
		if !strings.Contains(logged, "injectedFAKE") || strings.Contains(logged, `injected\nFAKE`) {
			t.Fatalf("в журнале сырой перевод строки или потеряна причина: %q", logged)
		}
	})

	t.Run("reload.request durability", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, log)
		set := &registry.Set{ID: "s", Port: 19994, Token: "k"}
		cmd := sleepCmd(t)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		done := make(chan struct{})
		close(done)
		rt.mu.Lock()
		rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: done}
		rt.mu.Unlock()
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			if strings.HasSuffix(path, "reload.request") {
				return &atomicfile.CommittedError{Err: errors.New("injected\nFAKE")}
			}
			return nil
		}
		t.Cleanup(func() { writeAtomic = prev })
		if _, err := rt.Reload(context.Background(), set, nil); err != nil {
			t.Fatalf("Reload: %v", err)
		}
		logged := buf.String()
		if !strings.Contains(logged, "запрос перезагрузки записан без подтверждения durability") ||
			!strings.Contains(logged, "injectedFAKE") || strings.Contains(logged, `injected\nFAKE`) {
			t.Fatalf("в журнале сырой перевод строки или потеряна причина: %q", logged)
		}
	})

	t.Run("status read error", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data\nFAKE")
		set := &registry.Set{ID: "s", Port: 19995, Token: "k"}
		if err := os.MkdirAll(ReloadStatusPath(dataDir, set.ID), 0o700); err != nil {
			t.Fatal(err)
		}
		buf, log := phase2BufferLog(t)
		rt := NewRuntime(dataDir, "/bin/true", "", nil, log)
		cmd := sleepCmd(t)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		done := make(chan struct{})
		close(done)
		rt.mu.Lock()
		rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: done}
		rt.mu.Unlock()
		if _, err := rt.Reload(context.Background(), set, nil); err != nil {
			t.Fatalf("Reload: %v", err)
		}
		logged := buf.String()
		if strings.Count(logged, "reload.status не прочитан") < 2 ||
			!strings.Contains(logged, "dataFAKE/sets/s/reload.status") ||
			strings.Contains(logged, `data\nFAKE`) {
			t.Fatalf("в журнале сырой путь с переводом строки или нет причин чтения: %q", logged)
		}
	})

	t.Run("logReload id and error", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, log)
		rt.logReload("s\nFAKE", ReloadOutcome{})
		logged := buf.String()
		if !strings.Contains(logged, "sFAKE") || strings.Contains(logged, `s\nFAKE`) {
			t.Fatalf("logReload с id: сырой перевод строки: %q", logged)
		}
		buf2, log2 := phase2BufferLog(t)
		rt2 := NewRuntime(t.TempDir(), "/bin/true", "", nil, log2)
		rt2.logReload("s\nFAKE", ReloadOutcome{Error: "boom\nFAKE"})
		logged2 := buf2.String()
		if !strings.Contains(logged2, "sFAKE") || !strings.Contains(logged2, "boomFAKE") ||
			strings.Contains(logged2, `s\nFAKE`) || strings.Contains(logged2, `boom\nFAKE`) {
			t.Fatalf("logReload с ошибкой: сырой перевод строки: %q", logged2)
		}
	})
}

// Раунд 6 CodeQL: ошибки pruneLock в журнале санированы safelog.Value, но
// причина с путём остаётся (перевод строки в пути dataDir не ломает запись).
func TestPhase2PruneLockLogInjectionStripped(t *testing.T) {
	requirePOSIX(t, "перевод строки в имени каталога запрещён Windows")
	dir := filepath.Join(t.TempDir(), "data\nFAKE")
	for _, p := range []string{toollock.Path(dir, "s"), toollock.SkillsPath(dir, "s")} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	if _, err := WriteSetConfig(dir, "s", []byte(`{"servers":[{"name":"a"}]}`)); err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	logged := buf.String()
	if !strings.Contains(logged, "карантин инструментов не очищен") ||
		!strings.Contains(logged, "карантин скиллов не очищен") {
		t.Fatalf("в журнале нет Warn pruneLock: %q", logged)
	}
	if !strings.Contains(logged, "dataFAKE/sets/s/") || strings.Contains(logged, `data\nFAKE`) {
		t.Fatalf("в журнале сырой перевод строки или потерян путь: %q", logged)
	}
}
