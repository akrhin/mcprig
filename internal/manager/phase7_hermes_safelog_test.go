package manager

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// Paladin LOW-1: новый секрет ещё не привязан к серверам, а OpenBao уже
// вернул его в тексте ошибки; ни журнал, ни тело 500 не должны его цитировать.
func TestPhase7EnvPutOpenBaoScrubsNewUnboundSecret(t *testing.T) {
	const secret = "UNBOUND_NEW_SECRET_777_LONG"
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Data struct {
				Value string `json:"value"`
			} `json:"data"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "echo "+payload.Data.Value+"\nWARN forged")
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)

	w := e.do(t, http.MethodPut, "/api/env/NEW_UNBOUND", map[string]any{
		"value": secret, "store": "openbao",
	})
	status(t, w, http.StatusInternalServerError)
	out := buf.String()
	assertLogClean(t, out)
	if !strings.Contains(out, "секрет не сохранён") {
		t.Fatalf("нет записи об ошибке сохранения: %q", out)
	}
	if strings.Contains(out, secret) || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("секрет утёк: log=%q body=%q", out, w.Body.String())
	}

	// RemoteError сохраняется для следующих запросов и тоже не цитирует секрет.
	buf.Reset()
	w = e.do(t, http.MethodGet, "/api/env", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	if !strings.Contains(body, "remoteError") || strings.Contains(body, secret) {
		t.Fatalf("GET /api/env утёк remoteError: %s", body)
	}
}

// Paladin LOW-1: список /api/env отдаёт remoteError OpenBao; сохранённое в
// env.json значение, эхнутое ошибкой, в ответ не попадает.
func TestPhase7EnvListOpenBaoScrubsStoredSecret(t *testing.T) {
	const secret = "STORED_ENV_SECRET_888_LONG"
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "echo "+secret+"\nWARN forged")
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	if err := e.m.sec.local.set("STORED", secret); err != nil {
		t.Fatalf("env.json: %v", err)
	}

	w := e.do(t, http.MethodGet, "/api/env", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	if !strings.Contains(body, "remoteError") {
		t.Fatalf("нет remoteError в ответе: %s", body)
	}
	if strings.Contains(body, secret) || strings.Contains(buf.String(), secret) {
		t.Fatalf("секрет утёк: body=%q log=%q", body, buf.String())
	}
}

// Paladin LOW-2: секрет из reload.status (error) не попадает ни в журнал, ни
// в ответ API — ни значение ${VAR} сервера, ни несвязанное значение env.json.
func TestPhase7ReloadStatusSecretScrubbedFromLogAndAPI(t *testing.T) {
	requirePOSIX(t, "Reload опирается на SIGHUP, не доставляемый на Windows")
	shortenReloadBudget(t, 300*time.Millisecond)
	const unbound = "RELOAD_STATUS_UNBOUND_SECRET_LONG"
	const expanded = "RELOAD_STATUS_EXPANDED_SECRET_LONG"

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	if err := e.m.sec.local.set("UNBOUND_RELOAD", unbound); err != nil {
		t.Fatalf("env.json UNBOUND_RELOAD: %v", err)
	}
	if err := e.m.sec.local.set("REF_RELOAD", expanded); err != nil {
		t.Fatalf("env.json REF_RELOAD: %v", err)
	}
	e.addServerWithEnv(t, "leaker", map[string]string{"K": "${REF_RELOAD}"})
	id := e.addSet(t, "reload", "leaker")
	set := e.m.store.Set(id)

	cmd := sleepCmd(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	e.m.rt.mu.Lock()
	e.m.rt.procs[id] = &process{
		cmd: cmd, pid: cmd.Process.Pid, port: set.Port, startedAt: time.Now(), done: make(chan struct{}),
	}
	e.m.rt.mu.Unlock()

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
				"nonce": req.Nonce, "generation": 1, "applied": []string{},
				"error": "не удалось: " + unbound + " и " + expanded + "\nWARN forged",
			})
			return os.WriteFile(ReloadStatusPath(e.dir, id), ack, 0o600)
		}
		return nil
	}
	t.Cleanup(func() { writeAtomic = prev })

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	out := buf.String()
	assertLogClean(t, out)
	for _, secret := range []string{unbound, expanded} {
		if strings.Contains(body, secret) || strings.Contains(out, secret) {
			t.Fatalf("секрет %q утёк: body=%q log=%q", secret, body, out)
		}
	}
	if !strings.Contains(out, "***") || !strings.Contains(body, "***") {
		t.Fatalf("маска не сработала: body=%q log=%q", body, out)
	}
}

// Paladin LOW-2: RemoteError OpenBao в conflictErr старта маскируется до
// ответа 409 и не цитирует секрет сервера.
func TestPhase7StartConflictScrubsOpenBaoRemoteErrorSecret(t *testing.T) {
	const secret = "OPENBAO_CONFLICT_SECRET_999_LONG"
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "echo "+secret+"\nWARN forged")
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServerWithEnv(t, "leaker", map[string]string{"K": "${MISSING_VAR}", "L": secret})
	id := e.addSet(t, "main", "leaker")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusConflict)
	body := w.Body.String()
	out := buf.String()
	if !strings.Contains(body, "источник не найден") {
		t.Fatalf("ответ потерял причину: %s", body)
	}
	if strings.Contains(body, secret) || strings.Contains(out, secret) {
		t.Fatalf("секрет утёк: body=%q log=%q", body, out)
	}
}
