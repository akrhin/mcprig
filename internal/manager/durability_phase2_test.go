package manager

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
)

func phase2CommittedSeam(t *testing.T, match func(path string) bool) {
	t.Helper()
	prev := writeAtomic
	writeAtomic = func(path string, body []byte) error {
		if err := atomicfile.WriteNoSync(path, body); err != nil {
			return err
		}
		if match(path) {
			return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
		}
		return nil
	}
	t.Cleanup(func() { writeAtomic = prev })
}

// Раунд 3, п.2: WriteSetConfig при committed-ошибке отдаёт путь и явную
// durability-ошибку (файл уже записан), обычная ошибка до rename — без пути.
func TestPhase2WriteSetConfigCommittedDurability(t *testing.T) {
	body := []byte(`{"servers":[{"name":"a"}]}`)

	t.Run("committed", func(t *testing.T) {
		phase2CommittedSeam(t, func(string) bool { return true })
		dir := t.TempDir()
		path, err := WriteSetConfig(dir, "s", body)
		if err == nil || !atomicfile.Committed(err) || !strings.Contains(err.Error(), "durability") || !strings.Contains(err.Error(), "injected") {
			t.Fatalf("WriteSetConfig err = %v, ждали committed durability error", err)
		}
		if path == "" {
			t.Fatal("путь записанного servers.json потерян")
		}
		if got, rerr := os.ReadFile(path); rerr != nil || string(got) != string(body) {
			t.Fatalf("servers.json на диске: %q, %v", got, rerr)
		}
	})

	t.Run("pre-rename error", func(t *testing.T) {
		prev := writeAtomic
		writeAtomic = func(string, []byte) error { return errors.New("disk full") }
		t.Cleanup(func() { writeAtomic = prev })
		dir := t.TempDir()
		path, err := WriteSetConfig(dir, "s", body)
		if err == nil || atomicfile.Committed(err) || !strings.Contains(err.Error(), "disk full") {
			t.Fatalf("WriteSetConfig err = %v, ждали обычную ошибку", err)
		}
		if path != "" {
			t.Fatalf("при ошибке до rename путь должен быть пуст: %q", path)
		}
		if _, rerr := os.Stat(filepath.Join(dir, "sets", "s", "servers.json")); !os.IsNotExist(rerr) {
			t.Fatalf("servers.json не должен существовать: %v", rerr)
		}
	})
}

// Раунд 6 CodeQL: id набора с обходом каталога отвергается до MkdirAll и
// atomicfile.Write, каталог вне sets не создаётся.
func TestPhase2WriteSetConfigRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../escape", "a/b", "", "."} {
		path, err := WriteSetConfig(dataDir, id, []byte(`{"servers":[]}`))
		if err == nil || path != "" {
			t.Fatalf("WriteSetConfig(dataDir, %q) = %q, %v; ждали ошибку без пути", id, path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "escape")); !os.IsNotExist(err) {
		t.Fatalf("каталог вне sets создан: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "escape")); !os.IsNotExist(err) {
		t.Fatalf("каталог escape внутри dataDir создан: %v", err)
	}
}

// Раунд 3, п.2: committed-ошибка servers.json или reload.request не отменяет
// Reload: SIGHUP уходит, причина durability возвращается в результате.
func TestPhase2ReloadCommittedContinuesAndSignals(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	shortenReloadBudget(t, 100*time.Millisecond)
	for _, tc := range []struct {
		name   string
		suffix string
		port   int
	}{
		{"reload.request", "reload.request", 19993},
		{"servers.json", "servers.json", 19994},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			set := &registry.Set{ID: "s", Port: tc.port, Token: "k"}
			cmd := sleepCmd(t)
			cmd.Env = append(cmd.Env, sleepReadyEnv+"=1")
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waitCh := make(chan error, 1)
			waitDone := make(chan struct{})
			waitStarted := false
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				if waitStarted {
					<-waitDone
				} else {
					_ = cmd.Wait()
				}
			})
			if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
				t.Fatalf("помощник не готов: %q, %v", line, err)
			}
			go func() {
				defer close(waitDone)
				waitCh <- cmd.Wait()
			}()
			waitStarted = true
			rt.mu.Lock()
			rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: make(chan struct{})}
			rt.mu.Unlock()

			phase2CommittedSeam(t, func(path string) bool { return strings.HasSuffix(path, tc.suffix) })

			out, err := rt.Reload(context.Background(), set, nil)
			if err != nil {
				t.Fatalf("committed-ошибка не должна отменять Reload: %v", err)
			}
			if !strings.Contains(out.DurabilityError, tc.suffix) || !strings.Contains(out.DurabilityError, "durability") || !strings.Contains(out.DurabilityError, "injected") {
				t.Fatalf("DurabilityError = %q, ждали причину по %s", out.DurabilityError, tc.suffix)
			}
			if strings.Contains(out.Error, "не удалось записать") || !strings.Contains(out.Error, "не подтвердил перезагрузку") {
				t.Fatalf("Reload должен был дойти до ожидания ack: out.Error = %q", out.Error)
			}
			if raw, rerr := os.ReadFile(ReloadRequestPath(dir, set.ID)); rerr != nil || !strings.Contains(string(raw), `"nonce"`) {
				t.Fatalf("reload.request на диске: %s, %v", raw, rerr)
			}
			select {
			case werr := <-waitCh:
				if werr == nil || cmd.ProcessState == nil || !cmd.ProcessState.Exited() || cmd.ProcessState.ExitCode() != sleepHupExitCode {
					t.Fatalf("процесс не получил SIGHUP: state=%v wait=%v", cmd.ProcessState, werr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("процесс не завершился после SIGHUP")
			}
		})
	}
}

// Раунд 3, п.2: API reload отдаёт durabilityError и не считает записанный
// servers.json отказом — как для остановленного, так и для работающего набора.
func TestPhase2APIReloadCommittedDurability(t *testing.T) {
	t.Run("stopped set", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "s", "a")
		phase2CommittedSeam(t, func(path string) bool { return strings.HasSuffix(path, "servers.json") })

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
		status(t, w, http.StatusOK)
		got := decode[map[string]any](t, w)
		if got["reloaded"] != false || got["reason"] != "набор не запущен" {
			t.Fatalf("ответ остановленного набора = %v", got)
		}
		if msg, _ := got["durabilityError"].(string); !strings.Contains(msg, "servers.json") || !strings.Contains(msg, "durability") || !strings.Contains(msg, "injected") {
			t.Fatalf("durabilityError = %q", msg)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json")); err != nil {
			t.Fatalf("servers.json не записан: %v", err)
		}
	})

	t.Run("running set", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "s", "a")
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		phase2CommittedSeam(t, func(path string) bool { return strings.HasSuffix(path, "servers.json") })

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
		status(t, w, http.StatusOK)
		got := decode[map[string]any](t, w)
		if msg, _ := got["durabilityError"].(string); !strings.Contains(msg, "servers.json") || !strings.Contains(msg, "durability") || !strings.Contains(msg, "injected") {
			t.Fatalf("durabilityError = %q, тело: %s", msg, w.Body.String())
		}
	})
}
