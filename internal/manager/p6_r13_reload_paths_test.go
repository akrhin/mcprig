package manager

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

type p6R13ServerPutResp struct {
	Reloaded     []string          `json:"reloaded"`
	Restarted    []string          `json:"restarted"`
	ReloadErrors map[string]string `json:"reloadErrors"`
}

type p6R13EnvResp struct {
	Restarted       []string          `json:"restarted"`
	Skipped         []skippedRestart  `json:"skipped"`
	ReloadErrors    map[string]string `json:"reloadErrors"`
	Error           string            `json:"error"`
	DurabilityError string            `json:"durabilityError"`
}

func p6R13HasSetsPath(s string) bool {
	return strings.Contains(s, "sets/") || strings.Contains(s, "sets\\")
}

// p6R13SleepProc публикует живой процесс-заглушку: SIGHUP ему не страшен, а
// reload.status никто не пишет — ожидание ack упирается в бюджет.
func p6R13SleepProc(t *testing.T, e *env, id string) {
	t.Helper()
	set := e.m.store.Set(id)
	if set == nil {
		t.Fatal("набор не найден")
	}
	cmd := sleepCmd(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	e.m.rt.mu.Lock()
	e.m.rt.procs[id] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, startedAt: time.Now(), done: done}
	e.m.rt.mu.Unlock()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		close(done)
		e.m.rt.mu.Lock()
		delete(e.m.rt.procs, id)
		e.m.rt.mu.Unlock()
	})
}

// R13: reloadSetsUsing после правки сервера (не env) берёт один снимок
// серверов и локальный/кэшированный инвентарь: ни OpenBao, ни Resolve, ни
// сырого текста в ответе при неполном инвентаре.
func TestP6R13ServerPutReloadUsesSnapshotInventory(t *testing.T) {
	const varName = "P6_R13_SRV_RELOAD_VAR"
	const secret = "p6r13srvreloadval"
	const budget = 350 * time.Millisecond
	for _, mode := range []string{"out-error", "restart-needed", "ack-timeout", "write-error"} {
		for _, complete := range []bool{false, true} {
			name := mode + "-incomplete"
			if complete {
				name = mode + "-complete"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("BAO_ADDR", "")
				t.Setenv("OPENBAO_ADDR", "")
				stub := newP6R10BaoStub(t, "")
				e := newEnv(t, AuthOptions{Off: true})
				id := p6R11SetupSet(t, e, varName, secret)
				limit := 2 * time.Second
				switch mode {
				case "out-error":
					p6R11Start(t, e, id)
					prevReason := reloadUnsupportedReason
					reloadUnsupportedReason = func() string { return "отказ: " + secret }
					t.Cleanup(func() { reloadUnsupportedReason = prevReason })
				case "write-error":
					p6R11Start(t, e, id)
					prevWrite := writeAtomic
					writeAtomic = func(path string, body []byte) error {
						if strings.HasSuffix(path, "servers.json") {
							return errors.New("disk full " + secret + " path " + path)
						}
						return prevWrite(path, body)
					}
					t.Cleanup(func() { writeAtomic = prevWrite })
				case "restart-needed":
					p6R11ReloadAcker(t, e, id, []string{"port"})
					shortenReloadBudget(t, 800*time.Millisecond)
				case "ack-timeout":
					requirePOSIX(t, "SIGHUP не доставляется на Windows")
					shortenReloadBudget(t, budget)
					p6R13SleepProc(t, e, id)
					obstructReloadStatus(t, ReloadStatusPath(e.dir, id))
					limit = budget + 1500*time.Millisecond
				}
				p6R11PrepareInventory(t, e, varName, complete)
				p6R10AttachBao(e.m.sec, stub.url)
				calls := p6R11ResetResolve(t)

				w := p6R11DoBounded(t, limit, "PUT server reload "+mode, stub, func() *httptest.ResponseRecorder {
					return e.do(t, http.MethodPut, "/api/servers/a", map[string]any{"expose": []string{"prompts"}})
				})
				status(t, w, http.StatusOK)
				body := w.Body.String()
				got := decode[p6R13ServerPutResp](t, w)
				if len(got.Reloaded) != 0 {
					t.Fatalf("%s: reloaded=%v, ждали пусто", mode, got.Reloaded)
				}
				msg := got.ReloadErrors[id]
				if msg == "" {
					t.Fatalf("%s: нет reloadErrors[%s]: %s", mode, id, body)
				}
				if strings.Contains(body, secret) || strings.Contains(body, e.dir) {
					t.Fatalf("%s: ответ утёк секретом/путём: %s", mode, body)
				}
				if !complete {
					if msg != reloadHiddenDetails {
						t.Fatalf("%s: reloadErrors при неполном инвентаре = %q", mode, msg)
					}
					if strings.Contains(body, "не подтверждено") || strings.Contains(body, "disk full") || strings.Contains(body, "отказ:") || strings.Contains(body, "не применена") {
						t.Fatalf("%s: сырой текст утёк при неполном инвентаре: %s", mode, body)
					}
				} else {
					if strings.Contains(msg, reloadHiddenDetails) {
						t.Fatalf("%s: reloadErrors скрыт при полном инвентаре: %q", mode, msg)
					}
					switch mode {
					case "out-error":
						if !strings.Contains(msg, "***") || !strings.Contains(msg, "отказ:") {
							t.Fatalf("out-error: reloadErrors = %q", msg)
						}
					case "restart-needed":
						reason := reloadUnsupportedReason()
						switch {
						case reason != "":
							if !strings.Contains(msg, reason) || strings.Contains(msg, secret) || strings.Contains(msg, reloadHiddenDetails) {
								t.Fatalf("restart-needed на платформе без reload: reloadErrors = %q", msg)
							}
						case !strings.Contains(msg, "нужен перезапуск: port"):
							t.Fatalf("restart-needed: reloadErrors = %q", msg)
						}
					case "ack-timeout":
						if !strings.Contains(msg, "не подтверждено") {
							t.Fatalf("ack-timeout: reloadErrors = %q", msg)
						}
					case "write-error":
						if !strings.Contains(msg, "disk full") || !strings.Contains(msg, "***") || !strings.Contains(msg, "sets"+string(filepath.Separator)) {
							t.Fatalf("write-error: reloadErrors = %q", msg)
						}
					}
				}
				if got := stub.requests.Load(); got != 0 {
					t.Fatalf("%s: PUT server сходил в OpenBao %d раз, ждали 0", mode, got)
				}
				if got := calls(); got != 0 {
					t.Fatalf("%s: PUT server вызвал Resolve %d раз, ждали 0", mode, got)
				}
				p6R11ConfigHasRaw(t, e, id, varName, secret)
			})
		}
	}
}

// R13: restartSetsUsing после env-правки сервера не зовёт setSecrets/Resolve,
// а отказ RestartSet скраблен в ответе и журнале (hidden при неполном).
func TestP6R13ServerPutRestartUsesSnapshotInventory(t *testing.T) {
	const varName = "P6_R13_SRV_RESTART_VAR"
	const secret = "p6r13srvrestartval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("BAO_ADDR", "")
			t.Setenv("OPENBAO_ADDR", "")
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			p6R11PrepareInventory(t, e, varName, complete)
			stub := p6R11AttachStub(t, e, "")
			failRestart(t, e)
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, 2*time.Second, "PUT server restart", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/servers/a", map[string]any{
					"name": "a", "transport": "stdio", "command": []string{"/bin/true"},
					"env": map[string]string{"K": "${" + varName + "}", "EXTRA": "1"},
				})
			})
			status(t, w, http.StatusOK)
			body := w.Body.String()
			got := decode[p6R13ServerPutResp](t, w)
			if len(got.Reloaded) != 0 {
				t.Fatalf("reloaded=%v, ждали пусто", got.Reloaded)
			}
			msg := got.ReloadErrors[id]
			logged := buf.String()
			if strings.Contains(body, secret) || strings.Contains(logged, secret) {
				t.Fatal("секрет утёк в ответ или лог")
			}
			if complete {
				if !strings.Contains(msg, "менеджер остановлен") || strings.Contains(msg, e.dir) || strings.Contains(msg, reloadHiddenDetails) {
					t.Fatalf("reloadErrors = %q", msg)
				}
				if !strings.Contains(logged, "перезапуск набора после правки окружения сервера не удался") || !strings.Contains(logged, "менеджер остановлен") {
					t.Fatalf("complete-лог не назвал причину: %q", logged)
				}
			} else {
				if msg != reloadHiddenDetails {
					t.Fatalf("reloadErrors при неполном инвентаре = %q", msg)
				}
				if strings.Contains(body, "менеджер остановлен") {
					t.Fatalf("ответ утёк сырой причиной: %s", body)
				}
				if !strings.Contains(logged, reloadHiddenDetails) || strings.Contains(logged, "менеджер остановлен") {
					t.Fatalf("incomplete-лог не скрыт: %q", logged)
				}
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("PUT server restart сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("PUT server restart вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R13: PUT и DELETE /api/env/<name> идут через restartSetsUsingEnv по
// локальному/кэшированному инвентарю: без OpenBao/Resolve, без ожидания
// стаба; полный инвентарь скрабит ответ/лог, неполный — скрывает.
func TestP6R13EnvPutDeleteUseSnapshotInventory(t *testing.T) {
	const varName = "P6_R13_ENV_VAR"
	const secret = "p6r13envwriteval"
	for _, mode := range []string{"put-complete", "put-incomplete", "delete-skips", "delete-restart", "write-error"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("BAO_ADDR", "")
			t.Setenv("OPENBAO_ADDR", "")
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			id := p6R11SetupSet(t, e, varName, secret)
			if mode == "delete-restart" {
				// Переменная остаётся в окружении процесса: DELETE из local
				// запускает набор по полному локальному инвентарю.
				t.Setenv(varName, secret)
			}
			p6R11Start(t, e, id)

			var stub *p6R10BaoStub
			var calls func() int64
			if mode != "write-error" {
				stub = p6R11AttachStub(t, e, "")
				failRestart(t, e)
				calls = p6R11ResetResolve(t)
			}
			if mode == "put-incomplete" {
				prevHook := restartSetsUsingEnvPickedHook
				restartSetsUsingEnvPickedHook = func() {
					if _, err := e.m.sec.local.delete(varName); err != nil {
						t.Errorf("env.json delete в шве: %v", err)
					}
					e.m.sec.cacheDrop(varName)
				}
				t.Cleanup(func() { restartSetsUsingEnvPickedHook = prevHook })
			}

			var restoreWrite func()
			if mode == "write-error" {
				prevWrite := writeAtomic
				writeAtomic = func(path string, body []byte) error {
					if strings.HasSuffix(path, "servers.json") {
						return errors.New("disk full " + secret + " path " + path)
					}
					return prevWrite(path, body)
				}
				restoreWrite = func() { writeAtomic = prevWrite }
			}
			if restoreWrite != nil {
				t.Cleanup(restoreWrite)
			}

			var w *httptest.ResponseRecorder
			limit := 2 * time.Second
			switch mode {
			case "delete-skips", "delete-restart":
				w = p6R11DoBounded(t, limit, "DELETE env "+mode, stub, func() *httptest.ResponseRecorder {
					return e.do(t, http.MethodDelete, "/api/env/"+varName+"?store=local", nil)
				})
			default:
				w = p6R11DoBounded(t, limit, "PUT env "+mode, stub, func() *httptest.ResponseRecorder {
					return e.do(t, http.MethodPut, "/api/env/"+varName, map[string]any{"value": secret, "store": "local"})
				})
			}
			body := w.Body.String()
			logged := buf.String()
			if strings.Contains(body, secret) || strings.Contains(body, e.dir) || strings.Contains(logged, secret) {
				t.Fatalf("%s: секрет/путь утёк: body=%s log=%q", mode, body, logged)
			}

			switch mode {
			case "delete-skips":
				status(t, w, http.StatusOK)
				got := decode[p6R13EnvResp](t, w)
				if len(got.Restarted) != 0 || len(got.ReloadErrors) != 0 || len(got.Skipped) != 1 {
					t.Fatalf("DELETE: restarted=%v reloadErrors=%v skipped=%+v", got.Restarted, got.ReloadErrors, got.Skipped)
				}
				if got.Skipped[0].Set != id || len(got.Skipped[0].Missing) != 1 || got.Skipped[0].Missing[0] != varName {
					t.Fatalf("DELETE skipped=%+v", got.Skipped[0])
				}
			case "delete-restart":
				status(t, w, http.StatusOK)
				got := decode[p6R13EnvResp](t, w)
				msg := got.ReloadErrors[id]
				if len(got.Restarted) != 0 || len(got.Skipped) != 0 || !strings.Contains(msg, "менеджер остановлен") || strings.Contains(msg, reloadHiddenDetails) {
					t.Fatalf("delete-restart: restarted=%v skipped=%+v reloadErrors=%q", got.Restarted, got.Skipped, msg)
				}
				if !strings.Contains(logged, "перезапуск набора после смены секрета не удался") || !strings.Contains(logged, "менеджер остановлен") {
					t.Fatalf("delete-restart: лог не назвал причину: %q", logged)
				}
			case "write-error":
				status(t, w, http.StatusOK)
				got := decode[p6R13EnvResp](t, w)
				msg := got.ReloadErrors[id]
				if len(got.Restarted) != 0 || !strings.Contains(msg, "disk full") || !strings.Contains(msg, "***") || !strings.Contains(msg, "sets"+string(filepath.Separator)) || strings.Contains(msg, reloadHiddenDetails) {
					t.Fatalf("write-error: restarted=%v reloadErrors=%q", got.Restarted, msg)
				}
				if !strings.Contains(logged, "перезапуск набора после смены секрета не удался") || !strings.Contains(logged, "***") || !strings.Contains(logged, "disk full") {
					t.Fatalf("write-error: лог не скраблен: %q", logged)
				}
			case "put-complete", "put-incomplete":
				status(t, w, http.StatusOK)
				got := decode[p6R13EnvResp](t, w)
				msg := got.ReloadErrors[id]
				if len(got.Restarted) != 0 {
					t.Fatalf("%s: restarted=%v, ждали пусто", mode, got.Restarted)
				}
				if mode == "put-complete" {
					if !strings.Contains(msg, "менеджер остановлен") || strings.Contains(msg, reloadHiddenDetails) {
						t.Fatalf("put-complete: reloadErrors = %q", msg)
					}
					if !strings.Contains(logged, "перезапуск набора после смены секрета не удался") || !strings.Contains(logged, "менеджер остановлен") {
						t.Fatalf("put-complete: лог не назвал причину: %q", logged)
					}
				} else {
					if msg != reloadHiddenDetails || strings.Contains(body, "менеджер остановлен") {
						t.Fatalf("put-incomplete: reloadErrors = %q body=%s", msg, body)
					}
					if !strings.Contains(logged, reloadHiddenDetails) || strings.Contains(logged, "менеджер остановлен") {
						t.Fatalf("put-incomplete: лог не скрыт: %q", logged)
					}
				}
			}

			if stub != nil && calls != nil {
				if got := stub.requests.Load(); got != 0 {
					t.Fatalf("%s: сходил в OpenBao %d раз, ждали 0", mode, got)
				}
				if got := calls(); got != 0 {
					t.Fatalf("%s: вызвал Resolve %d раз, ждали 0", mode, got)
				}
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R13: журнал reloadSetsUsing на ошибке записи не пишет сырой err: полный
// инвентарь — «***» (путь dataDir допустим), неполный — reloadHiddenDetails.
func TestP6R13ServerPutReloadLogsScrubSecrets(t *testing.T) {
	const varName = "P6_R13_RELOAD_LOG_VAR"
	const secret = "p6r13reloadlogval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("BAO_ADDR", "")
			t.Setenv("OPENBAO_ADDR", "")
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			p6R11PrepareInventory(t, e, varName, complete)
			stub := p6R11AttachStub(t, e, "")
			prevWrite := writeAtomic
			writeAtomic = func(path string, body []byte) error {
				if strings.HasSuffix(path, "servers.json") {
					return errors.New("disk full " + secret + " path " + path)
				}
				return prevWrite(path, body)
			}
			t.Cleanup(func() { writeAtomic = prevWrite })
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, 2*time.Second, "PUT server reload log", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/servers/a", map[string]any{"expose": []string{"prompts"}})
			})
			status(t, w, http.StatusOK)
			body := w.Body.String()
			logged := buf.String()
			got := decode[p6R13ServerPutResp](t, w)
			msg := got.ReloadErrors[id]
			if strings.Contains(body, secret) || strings.Contains(body, e.dir) || strings.Contains(logged, secret) {
				t.Fatalf("секрет/путь утёк: body=%s log=%q", body, logged)
			}
			if complete {
				if !strings.Contains(msg, "***") || !strings.Contains(msg, "disk full") || strings.Contains(msg, reloadHiddenDetails) {
					t.Fatalf("reloadErrors = %q", msg)
				}
				if !strings.Contains(logged, "reload набора после правки сервера не удался") || !strings.Contains(logged, "***") || !strings.Contains(logged, "disk full") || strings.Contains(logged, reloadHiddenDetails) {
					t.Fatalf("complete-лог не скраблен: %q", logged)
				}
			} else {
				if msg != reloadHiddenDetails {
					t.Fatalf("reloadErrors при неполном инвентаре = %q", msg)
				}
				if !strings.Contains(logged, reloadHiddenDetails) || strings.Contains(logged, "disk full") || p6R13HasSetsPath(logged) {
					t.Fatalf("incomplete-лог не скрыт: %q", logged)
				}
				if strings.Contains(body, "disk full") || p6R13HasSetsPath(body) {
					t.Fatalf("ответ утёк сырым текстом: %s", body)
				}
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("reload с логом сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("reload с логом вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R13: durability-ветка PUT /api/env/<name> скрабит error/durabilityError и
// reloadErrors, а на неполном инвентаре скрывает причину отката набора.
func TestP6R13EnvPutDurabilityIncomplete(t *testing.T) {
	const varName = "P6_R13_ENV_DUR_VAR"
	const secret = "p6r13" + "envdurval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("BAO_ADDR", "")
			t.Setenv("OPENBAO_ADDR", "")
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			failRestart(t, e)
			if !complete {
				prevHook := restartSetsUsingEnvPickedHook
				restartSetsUsingEnvPickedHook = func() {
					if _, err := e.m.sec.local.delete(varName); err != nil {
						t.Errorf("env.json delete в шве: %v", err)
					}
					e.m.sec.cacheDrop(varName)
				}
				t.Cleanup(func() { restartSetsUsingEnvPickedHook = prevHook })
			}
			prevWrite := writeAtomic
			injected := false
			writeAtomic = func(path string, body []byte) error {
				if err := prevWrite(path, body); err != nil {
					return err
				}
				if !injected && strings.HasSuffix(path, "env.json") {
					injected = true
					return &atomicfile.CommittedError{Err: errors.New("durability " + secret)}
				}
				return nil
			}
			t.Cleanup(func() { writeAtomic = prevWrite })

			w := p6R11DoBounded(t, 2*time.Second, "PUT env durability", nil, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/env/"+varName, map[string]any{"value": secret, "store": "local"})
			})
			status(t, w, http.StatusInternalServerError)
			body := w.Body.String()
			logged := buf.String()
			got := decode[p6R13EnvResp](t, w)
			if strings.Contains(body, secret) || strings.Contains(body, e.dir) || strings.Contains(logged, secret) {
				t.Fatalf("durability: секрет/путь утёк: body=%s log=%q", body, logged)
			}
			for field, val := range map[string]string{"error": got.Error, "durabilityError": got.DurabilityError} {
				if !strings.Contains(val, "durability") || !strings.Contains(val, "***") {
					t.Fatalf("durability %s = %q", field, val)
				}
			}
			msg := got.ReloadErrors[id]
			if complete {
				if !strings.Contains(msg, "менеджер остановлен") || strings.Contains(msg, reloadHiddenDetails) {
					t.Fatalf("durability complete reloadErrors = %q", msg)
				}
				if !strings.Contains(logged, "менеджер остановлен") {
					t.Fatalf("durability complete лог: %q", logged)
				}
			} else {
				if msg != reloadHiddenDetails {
					t.Fatalf("durability incomplete reloadErrors = %q", msg)
				}
				if !strings.Contains(logged, reloadHiddenDetails) || strings.Contains(logged, "менеджер остановлен") {
					t.Fatalf("durability incomplete лог не скрыт: %q", logged)
				}
				if strings.Contains(body, "менеджер остановлен") {
					t.Fatalf("durability incomplete ответ утёк: %s", body)
				}
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}
