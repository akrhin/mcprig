package manager

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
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

// R13: PUT и DELETE /api/env/<name> идут через restartSetsUsingEnv:
// функциональный pre-check резолвит источник (включая OpenBao), а текст
// ошибки/durability скрабится по локальному/кэшированному снимку: без второго
// Resolve/OpenBao и без ожидания стаба.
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
			if mode != "write-error" {
				failRestart(t, e)
			}
			calls := p6R11ResetResolve(t)

			var stub *p6R10BaoStub
			var preCheckResolve int64
			switch mode {
			case "delete-skips":
				stub = p6R11AttachStub(t, e, "")
				stub.unblock()
			case "write-error":
				prevHook := restartSetsUsingEnvPickedHook
				restartSetsUsingEnvPickedHook = func() {
					preCheckResolve = calls()
				}
				t.Cleanup(func() { restartSetsUsingEnvPickedHook = prevHook })
			default:
				stub = newP6R10BaoStub(t, "")
				prevHook := restartSetsUsingEnvPickedHook
				restartSetsUsingEnvPickedHook = func() {
					if mode == "put-incomplete" {
						if _, err := e.m.sec.local.delete(varName); err != nil {
							t.Errorf("env.json delete в шве: %v", err)
						}
						e.m.sec.cacheDrop(varName)
					}
					// Стаб подключается после pre-check: ветка ошибки обязана
					// обойтись кэшированным/локальным снимком.
					p6R10AttachBao(e.m.sec, stub.url)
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

			if mode == "write-error" {
				if preCheckResolve != 1 {
					t.Fatalf("write-error: pre-check Resolve = %d, ждали 1", preCheckResolve)
				}
				// Отказ записи servers.json происходит в startLocked после его
				// собственной проверки жизнеспособности: ещё один Resolve по
				// кэшу, не OpenBao; ветка ошибки третьего не добавляет.
				if got := calls(); got != 2 {
					t.Fatalf("write-error: Resolve вызван %d раз, ждали pre-check + viability при старте = 2", got)
				}
			} else if got := calls(); got != 1 {
				t.Fatalf("%s: Resolve вызван %d раз, ждали один functional pre-check", mode, got)
			}
			if stub != nil {
				wantBao := int64(0)
				if mode == "delete-skips" {
					wantBao = 1
				}
				if got := stub.requests.Load(); got != wantBao {
					t.Fatalf("%s: OpenBao запросов %d, ждали %d", mode, got, wantBao)
				}
			} else if mode != "write-error" {
				t.Fatalf("%s: стаб не создан", mode)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// p6R13StopSet гасит запущенный набор и дожидается закрытия done его процесса.
func p6R13StopSet(t *testing.T, e *env, id string, set *registry.Set) {
	t.Helper()
	t.Cleanup(func() {
		p := e.m.rt.proc(id)
		e.m.rt.Stop(set)
		if p != nil {
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
				t.Errorf("набор %s не завершился после Stop", id)
			}
		}
	})
}

// R13: functional pre-check restartSetsUsingEnv резолвит источник, включая
// OpenBao, и перезапускает набор, даже если ${VAR} есть только в OpenBao;
// замена pre-check на cached-логику ложно пропускает набор в skipped.
func TestP6R13EnvPrecheckResolvesOpenBao(t *testing.T) {
	const oldVal = "p6r13oldenvval"
	const newVal = "p6r13newenvval"
	const baoVal = "p6r13baoenval"
	t.Run("put restarts with openbao-only server ref", func(t *testing.T) {
		const putVar = "P6_R13_PUT_VAR"
		const baoVar = "P6_R13_BAO_ONLY"
		e := newEnv(t, AuthOptions{Off: true})
		stub := newP6R10BaoStub(t, baoVal)
		stub.unblock()
		p6R10AttachBao(e.m.sec, stub.url)
		e.addServerWithEnv(t, "db", map[string]string{"PV": "${" + putVar + "}", "BV": "${" + baoVar + "}"})
		id := e.addSet(t, "s", "db")
		if err := e.m.sec.local.set(putVar, oldVal); err != nil {
			t.Fatalf("env.json %s: %v", putVar, err)
		}
		set := e.m.store.Set(id)
		started, err := e.m.startSet(context.Background(), set)
		if err != nil {
			t.Fatalf("старт: %v", err)
		}
		p6R13StopSet(t, e, id, set)
		getApplied(t, started.Port)
		before := e.m.rt.proc(id)
		if before == nil {
			t.Fatal("процесс набора не запущен")
		}
		calls := p6R9CountSecrets(t)
		calls.Store(0)
		stub.requests.Store(0)
		e.m.sec.cacheDrop(baoVar)

		w := p6R11DoBounded(t, 5*time.Second, "PUT env OpenBao-only ref", stub, func() *httptest.ResponseRecorder {
			return e.do(t, http.MethodPut, "/api/env/"+putVar, map[string]any{"value": newVal, "store": "local"})
		})
		status(t, w, http.StatusOK)
		got := decode[p6R13EnvResp](t, w)
		body := w.Body.String()
		if len(got.Restarted) != 1 || got.Restarted[0] != id || len(got.Skipped) != 0 || len(got.ReloadErrors) != 0 {
			t.Fatalf("PUT: restarted=%v skipped=%+v reloadErrors=%v body=%s", got.Restarted, got.Skipped, got.ReloadErrors, body)
		}
		if strings.Contains(body, "нет переменной") {
			t.Fatalf("PUT ложно счёл OpenBao-only переменную отсутствующей: %s", body)
		}
		after := e.m.rt.proc(id)
		if after == nil || after == before || !e.m.rt.status(set).Running {
			t.Fatalf("PUT не заменил процесс набора: before=%p after=%p", before, after)
		}
		getApplied(t, started.Port)
		if got := calls.Load(); got < 1 {
			t.Fatalf("PUT pre-check не вызвал Resolve: %d", got)
		}
		if got := stub.requests.Load(); got != 2 {
			t.Fatalf("PUT: OpenBao запросов %d, ждали 2 (pre-check BAO_ONLY+%s)", got, putVar)
		}
	})

	t.Run("delete local restarts when openbao copy remains", func(t *testing.T) {
		const delVar = "P6_R13_DEL_VAR"
		e := newEnv(t, AuthOptions{Off: true})
		stub := newP6R10BaoStub(t, baoVal)
		stub.unblock()
		p6R10AttachBao(e.m.sec, stub.url)
		e.addServerWithEnv(t, "db", map[string]string{"DV": "${" + delVar + "}"})
		id := e.addSet(t, "s", "db")
		if err := e.m.sec.local.set(delVar, oldVal); err != nil {
			t.Fatalf("env.json %s: %v", delVar, err)
		}
		set := e.m.store.Set(id)
		started, err := e.m.startSet(context.Background(), set)
		if err != nil {
			t.Fatalf("старт: %v", err)
		}
		p6R13StopSet(t, e, id, set)
		getApplied(t, started.Port)
		before := e.m.rt.proc(id)
		if before == nil {
			t.Fatal("процесс набора не запущен")
		}
		calls := p6R9CountSecrets(t)
		calls.Store(0)
		stub.requests.Store(0)

		w := p6R11DoBounded(t, 5*time.Second, "DELETE env OpenBao copy", stub, func() *httptest.ResponseRecorder {
			return e.do(t, http.MethodDelete, "/api/env/"+delVar+"?store=local", nil)
		})
		status(t, w, http.StatusOK)
		got := decode[p6R13EnvResp](t, w)
		body := w.Body.String()
		if len(got.Restarted) != 1 || got.Restarted[0] != id || len(got.Skipped) != 0 || len(got.ReloadErrors) != 0 {
			t.Fatalf("DELETE: restarted=%v skipped=%+v reloadErrors=%v body=%s", got.Restarted, got.Skipped, got.ReloadErrors, body)
		}
		if strings.Contains(body, "нет переменной") {
			t.Fatalf("DELETE ложно счёл OpenBao-копию отсутствующей: %s", body)
		}
		after := e.m.rt.proc(id)
		if after == nil || after == before || !e.m.rt.status(set).Running {
			t.Fatalf("DELETE не заменил процесс набора: before=%p after=%p", before, after)
		}
		getApplied(t, started.Port)
		if got := calls.Load(); got < 1 {
			t.Fatalf("DELETE pre-check не вызвал Resolve: %d", got)
		}
		if got := stub.requests.Load(); got != 1 {
			t.Fatalf("DELETE: OpenBao запросов %d, ждали 1 (pre-check)", got)
		}
	})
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
