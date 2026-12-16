package manager

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
)

// phase2SyncBuffer — безопасный для фоновых горутин журнал теста.
type phase2SyncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *phase2SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *phase2SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func phase2BufferLog(t *testing.T) (*phase2SyncBuffer, *slog.Logger) {
	t.Helper()
	buf := &phase2SyncBuffer{}
	return buf, slog.New(slog.NewTextHandler(buf, nil))
}

// Раунд 4: ошибка записи servers.json в API reload не отдаёт абсолютный dataDir,
// но полная причина с путём остаётся в журнале (остановленный и работающий набор).
func TestPhase2ReloadWriteErrorHidesDataDir(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	for _, running := range []bool{false, true} {
		name := "stopped"
		if running {
			name = "running"
		}
		t.Run(name, func(t *testing.T) {
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			e.addServer(t, "a")
			id := e.addSet(t, "s", "a")
			if running {
				status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
			}
			badPath := filepath.Join(e.dir, "sets", id, "servers.json")
			prev := writeAtomic
			writeAtomic = func(string, []byte) error {
				return &os.PathError{Op: "open", Path: badPath, Err: errors.New("no space left")}
			}
			t.Cleanup(func() { writeAtomic = prev })

			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
			status(t, w, http.StatusInternalServerError)
			body := w.Body.String()
			if strings.Contains(body, e.dir) {
				t.Fatalf("ответ API содержит абсолютный dataDir: %s", body)
			}
			if !strings.Contains(body, "no space left") {
				t.Fatalf("ответ API потерял причину: %s", body)
			}
			logged := buf.String()
			if !strings.Contains(logged, e.dir) || !strings.Contains(logged, "no space left") {
				t.Fatalf("в журнале нет полной причины с путём: %s", logged)
			}
		})
	}
}

// Раунд 4: reloadSetView (PUT набора, выдача ключей, скиллы) возвращает
// scrubbed ошибку, а в журнале оставляет полный путь.
func TestPhase2ReloadSetViewHidesDataDir(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	badPath := filepath.Join(e.dir, "sets", id, "servers.json")
	prev := writeAtomic
	writeAtomic = func(string, []byte) error {
		return &os.PathError{Op: "open", Path: badPath, Err: errors.New("no space left")}
	}
	t.Cleanup(func() { writeAtomic = prev })

	set := e.m.store.Set(id)
	_, err := e.m.reloadSetView(context.Background(), set)
	if err == nil {
		t.Fatal("reloadSetView не вернул ошибку записи")
	}
	if strings.Contains(err.Error(), e.dir) {
		t.Fatalf("ошибка reloadSetView содержит абсолютный dataDir: %v", err)
	}
	if !strings.Contains(err.Error(), "no space left") {
		t.Fatalf("ошибка reloadSetView потеряла причину: %v", err)
	}
	logged := buf.String()
	if !strings.Contains(logged, e.dir) || !strings.Contains(logged, "no space left") {
		t.Fatalf("в журнале нет полной причины с путём: %s", logged)
	}
}

// Раунд 4: durabilityError в API не содержит абсолютный путь, причина остаётся
// в журнале; проверены остановленный и работающий наборы.
func TestPhase2ReloadDurabilityErrorHidesDataDir(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	for _, running := range []bool{false, true} {
		name := "stopped"
		if running {
			name = "running"
		}
		t.Run(name, func(t *testing.T) {
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			e.addServer(t, "a")
			id := e.addSet(t, "s", "a")
			if running {
				status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
			}
			setDir := filepath.Join(e.dir, "sets", id)
			prev := writeAtomic
			writeAtomic = func(path string, body []byte) error {
				if err := atomicfile.WriteNoSync(path, body); err != nil {
					return err
				}
				return &atomicfile.CommittedError{Err: &os.PathError{
					Op: "open", Path: setDir, Err: errors.New("injected durability"),
				}}
			}
			t.Cleanup(func() { writeAtomic = prev })

			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
			status(t, w, http.StatusOK)
			body := w.Body.String()
			got := decode[map[string]any](t, w)
			msg, _ := got["durabilityError"].(string)
			if msg == "" || !strings.Contains(msg, "durability") || !strings.Contains(msg, "injected durability") {
				t.Fatalf("durabilityError = %q, тело: %s", msg, body)
			}
			if strings.Contains(body, e.dir) {
				t.Fatalf("ответ API содержит абсолютный dataDir: %s", body)
			}
			logged := buf.String()
			if !strings.Contains(logged, e.dir) || !strings.Contains(logged, "injected durability") {
				t.Fatalf("в журнале нет полной причины durability: %s", logged)
			}
		})
	}
}

// phase2SleepRuntime поднимает Runtime с ручным процессом sleep, чтобы Reload
// прошёл путь SIGHUP/ожидания ack без настоящего набора.
func phase2SleepRuntime(t *testing.T, dir string, logger *slog.Logger, port int, closedDone bool) (*Runtime, *registry.Set, *exec.Cmd) {
	t.Helper()
	rt := NewRuntime(dir, "/bin/true", "", nil, logger)
	set := &registry.Set{ID: "s", Port: port, Token: "k"}
	cmd := sleepCmd(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	done := make(chan struct{})
	if closedDone {
		close(done)
	}
	rt.mu.Lock()
	rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: done}
	rt.mu.Unlock()
	return rt, set, cmd
}

// Раунд 4: ReloadOutcome.Error/DurabilityError не несут абсолютный путь
// dataDir; полный путь и причина остаются в журнале.
func TestPhase2ReloadClientTextHidesDataDir(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	shortenReloadBudget(t, 100*time.Millisecond)
	t.Run("status read error", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		dir := t.TempDir()
		rt, set, _ := phase2SleepRuntime(t, dir, log, 19993, false)
		statusPath := ReloadStatusPath(dir, set.ID)
		if err := os.MkdirAll(statusPath, 0o700); err != nil {
			t.Fatal(err)
		}
		out, err := rt.Reload(context.Background(), set, nil)
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if strings.Contains(out.Error, dir) {
			t.Fatalf("out.Error содержит абсолютный dataDir: %q", out.Error)
		}
		if !strings.Contains(out.Error, "не удалось прочитать reload.status") || !strings.Contains(out.Error, "is a directory") {
			t.Fatalf("out.Error потерял причину чтения: %q", out.Error)
		}
		logged := buf.String()
		if !strings.Contains(logged, dir) || !strings.Contains(logged, "reload.status") {
			t.Fatalf("в журнале нет полного пути reload.status: %s", logged)
		}
	})

	t.Run("nonce reason with path", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		dir := t.TempDir()
		rt, set, _ := phase2SleepRuntime(t, dir, log, 19994, false)
		leakPath := filepath.Join(dir, "reload.request")
		status := map[string]any{
			"nonce": "", "generation": 0,
			"error": "reload.request не прочитан: open " + leakPath + ": is a directory",
		}
		raw, _ := json.Marshal(status)
		if err := os.MkdirAll(filepath.Join(dir, "sets", set.ID), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ReloadStatusPath(dir, set.ID), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := rt.Reload(context.Background(), set, nil)
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if strings.Contains(out.Error, dir) {
			t.Fatalf("out.Error содержит абсолютный dataDir: %q", out.Error)
		}
		if !strings.Contains(out.Error, "ответ без метки") || !strings.Contains(out.Error, "is a directory") {
			t.Fatalf("out.Error потерял причину ответа без метки: %q", out.Error)
		}
		logged := buf.String()
		if !strings.Contains(logged, dir) || !strings.Contains(logged, "reload.status без метки") {
			t.Fatalf("в журнале нет полного текста причины: %s", logged)
		}
	})

	t.Run("ack error with path", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		dir := t.TempDir()
		rt, set, _ := phase2SleepRuntime(t, dir, log, 19995, false)
		leakPath := filepath.Join(dir, "reload.status")
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			if strings.HasSuffix(path, "reload.request") {
				var req struct {
					Nonce string `json:"nonce"`
				}
				if err := json.Unmarshal(body, &req); err != nil {
					return err
				}
				ack, _ := json.Marshal(map[string]any{
					"nonce": req.Nonce, "generation": 2, "applied": []string{"a"},
					"error": "open " + leakPath + ": permission denied",
				})
				if err := os.WriteFile(ReloadStatusPath(dir, set.ID), ack, 0o600); err != nil {
					return err
				}
			}
			return nil
		}
		t.Cleanup(func() { writeAtomic = prev })

		out, err := rt.Reload(context.Background(), set, nil)
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if strings.Contains(out.Error, dir) {
			t.Fatalf("out.Error содержит абсолютный dataDir: %q", out.Error)
		}
		if !strings.Contains(out.Error, "permission denied") {
			t.Fatalf("out.Error потерял причину: %q", out.Error)
		}
		logged := buf.String()
		if !strings.Contains(logged, dir) || !strings.Contains(logged, "permission denied") {
			t.Fatalf("в журнале нет полного текста ошибки ack: %s", logged)
		}
	})

	t.Run("durability error with path", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		dir := t.TempDir()
		rt, set, _ := phase2SleepRuntime(t, dir, log, 19996, true)
		badPath := filepath.Join(dir, "sets", set.ID)
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			return &atomicfile.CommittedError{Err: &os.PathError{
				Op: "open", Path: badPath, Err: errors.New("injected durability"),
			}}
		}
		t.Cleanup(func() { writeAtomic = prev })

		out, err := rt.Reload(context.Background(), set, nil)
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if strings.Contains(out.DurabilityError, dir) {
			t.Fatalf("DurabilityError содержит абсолютный dataDir: %q", out.DurabilityError)
		}
		if !strings.Contains(out.DurabilityError, "durability") || !strings.Contains(out.DurabilityError, "injected durability") {
			t.Fatalf("DurabilityError потерял причину: %q", out.DurabilityError)
		}
		logged := buf.String()
		if !strings.Contains(logged, dir) || !strings.Contains(logged, "injected durability") {
			t.Fatalf("в журнале нет полной причины durability: %s", logged)
		}
	})
}
