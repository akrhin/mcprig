package manager

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
)

// p6R11SetupSet заводит набор с сервером, ссылающимся на ${VAR}. value
// непустой кладёт локальное значение в env.json (полный инвентарь); пустой —
// оставляет переменную неизвестной локальному кэшу (неполный инвентарь).
func p6R11SetupSet(t *testing.T, e *env, varName, value string) string {
	t.Helper()
	e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
	id := e.addSet(t, "s", "a")
	if value != "" {
		if err := e.m.sec.local.set(varName, value); err != nil {
			t.Fatalf("env.json %s: %v", varName, err)
		}
	}
	return id
}

func p6R11PrepareInventory(t *testing.T, e *env, varName string, complete bool) {
	t.Helper()
	if !complete {
		if _, err := e.m.sec.local.delete(varName); err != nil {
			t.Fatalf("env.json delete %s: %v", varName, err)
		}
	}
	e.m.sec.cacheDrop(varName)
}

func p6R11Start(t *testing.T, e *env, id string) {
	t.Helper()
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
}

func p6R11DoBounded(t *testing.T, limit time.Duration, what string, stub *p6R10BaoStub, do func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- do() }()
	select {
	case w := <-done:
		return w
	case <-time.After(limit):
		if stub != nil {
			stub.unblock()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		t.Fatalf("%s: ответ завис дольше %s", what, limit)
		return nil
	}
}

func p6R11AttachStub(t *testing.T, e *env, value string) *p6R10BaoStub {
	t.Helper()
	stub := newP6R10BaoStub(t, value)
	p6R10AttachBao(e.m.sec, stub.url)
	return stub
}

func p6R11ResetResolve(t *testing.T) func() int64 {
	t.Helper()
	calls := p6R9CountSecrets(t)
	calls.Store(0)
	return func() int64 { return calls.Load() }
}

func p6R11ReadView(t *testing.T, w *httptest.ResponseRecorder, noBody bool) (setView, map[string]string) {
	t.Helper()
	if noBody {
		p6RequireCodeNoBody(t, w, http.StatusOK)
	} else {
		status(t, w, http.StatusOK)
	}
	var got struct {
		setView
		Failed map[string]string `json:"failed"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("ответ не разобран: %v", err)
	}
	return got.setView, got.Failed
}

func p6R11ConfigHasRaw(t *testing.T, e *env, id, varName, secret string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(e.dir, "sets", id, "servers.json"))
	if err != nil {
		t.Fatalf("servers.json: %v", err)
	}
	if !strings.Contains(string(body), "${"+varName+"}") {
		t.Fatalf("servers.json потерял ссылку ${%s}", varName)
	}
	if strings.Contains(string(body), secret) {
		t.Fatal("servers.json содержит раскрытый секрет")
	}
}

// p6R11ReloadAcker изображает процесс набора, который отвечает reload.status
// с restartNeeded, но без error: контекстный ответ чистой ветки restartNeeded.
func p6R11ReloadAcker(t *testing.T, e *env, id string, restart []string) {
	t.Helper()
	set := e.m.store.Set(id)
	if set == nil {
		t.Fatal("набор не найден для acker")
	}
	cmd := sleepCmd(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	e.m.rt.mu.Lock()
	e.m.rt.procs[id] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, startedAt: time.Now(), done: done}
	e.m.rt.mu.Unlock()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var last string
		for {
			body, err := os.ReadFile(ReloadRequestPath(e.dir, id))
			if err == nil {
				var req struct {
					Nonce string `json:"nonce"`
				}
				if json.Unmarshal(body, &req) == nil && req.Nonce != "" && req.Nonce != last {
					last = req.Nonce
					raw, _ := json.Marshal(map[string]any{
						"nonce":         req.Nonce,
						"generation":    1,
						"at":            time.Now().UTC().Format(time.RFC3339),
						"applied":       []string{},
						"restartNeeded": restart,
					})
					path := ReloadStatusPath(e.dir, id)
					tmp := path + ".tmp"
					if os.WriteFile(tmp, raw, 0o600) == nil {
						_ = os.Rename(tmp, path)
					}
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() {
			close(stop)
			wg.Wait()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			close(done)
			e.m.rt.mu.Lock()
			delete(e.m.rt.procs, id)
			e.m.rt.mu.Unlock()
		})
	})
}

// R11 #1 (a): PUT с out.Error/restartNeeded не зовёт Resolve/OpenBao и не
// читает Store.Server для скраба: инвентарь по уже полученному снимку.
func TestP6R11PutReloadOutcomeUsesSnapshotInventory(t *testing.T) {
	const varName = "P6_R11_PUT_OUT_VAR"
	const secret = "p6r11putoutval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Off: true})
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			p6R11PrepareInventory(t, e, varName, complete)
			stub := p6R11AttachStub(t, e, "")
			calls := p6R11ResetResolve(t)

			prevReason := reloadUnsupportedReason
			reloadUnsupportedReason = func() string { return "отказ: " + secret }
			t.Cleanup(func() { reloadUnsupportedReason = prevReason })

			w := p6R11DoBounded(t, 2*time.Second, "PUT reload out.Error", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
			})
			view, failed := p6R11ReadView(t, w, false)
			if len(failed) != 0 {
				t.Fatalf("неожиданный failed: %v", failed)
			}
			if complete {
				if !strings.Contains(view.ReloadError, "***") || strings.Contains(view.ReloadError, secret) {
					t.Fatalf("reloadError не скраблен при полном инвентаре: %q", view.ReloadError)
				}
			} else if !strings.Contains(view.ReloadError, reloadHiddenDetails) || strings.Contains(view.ReloadError, secret) {
				t.Fatalf("reloadError не скрыт при неполном инвентаре: %q", view.ReloadError)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("PUT out.Error сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("PUT out.Error вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R11 #1 (a): чистая ветка restartNeeded без out.Error тоже берёт только
// локальный/кэшированный инвентарь.
func TestP6R11PutRestartNeededUsesSnapshotInventory(t *testing.T) {
	const varName = "P6_R11_PUT_RN_VAR"
	const secret = "p6r11putrnval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			stub := newP6R10BaoStub(t, "")
			e := newEnv(t, AuthOptions{Off: true})
			id := p6R11SetupSet(t, e, varName, secret)
			if !complete {
				if _, err := e.m.sec.local.delete(varName); err != nil {
					t.Fatalf("env.json delete: %v", err)
				}
			}
			e.m.sec.cacheDrop(varName)
			p6R10AttachBao(e.m.sec, stub.url)
			p6R11ReloadAcker(t, e, id, []string{"port"})
			shortenReloadBudget(t, 800*time.Millisecond)
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, 2*time.Second, "PUT restartNeeded", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
			})
			view, failed := p6R11ReadView(t, w, false)
			if len(failed) != 0 {
				t.Fatalf("неожиданный failed: %v", failed)
			}
			switch {
			case complete && reloadUnsupportedReason() != "":
				if !strings.Contains(view.ReloadError, reloadUnsupportedReason()) || strings.Contains(view.ReloadError, secret) {
					t.Fatalf("restartNeeded reloadError на платформе без reload = %q", view.ReloadError)
				}
			case complete:
				if !strings.Contains(view.ReloadError, "нужен перезапуск: port") || strings.Contains(view.ReloadError, secret) {
					t.Fatalf("restartNeeded reloadError = %q", view.ReloadError)
				}
			case !strings.Contains(view.ReloadError, reloadHiddenDetails) || strings.Contains(view.ReloadError, secret):
				t.Fatalf("restartNeeded reloadError при неполном инвентаре = %q", view.ReloadError)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("PUT restartNeeded сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("PUT restartNeeded вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R11 #1 (b): ack timeout на PUT не ходит в OpenBao/Resolve и остаётся
// ограниченным reloadBudget; при неполном инвентаре текст скрыт.
func TestP6R11PutReloadAckTimeoutNoOpenBao(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	const varName = "P6_R11_PUT_ACK_VAR"
	const secret = "p6r11ackval"
	const budget = 350 * time.Millisecond
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			stub := newP6R10BaoStub(t, "")
			e := newEnv(t, AuthOptions{Off: true})
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11PrepareInventory(t, e, varName, complete)
			p6R10AttachBao(e.m.sec, stub.url)
			shortenReloadBudget(t, budget)
			set := e.m.store.Set(id)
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
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, budget+1500*time.Millisecond, "PUT ack timeout", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
			})
			view, failed := p6R11ReadView(t, w, false)
			if len(failed) != 0 {
				t.Fatalf("неожиданный failed: %v", failed)
			}
			if complete {
				if !strings.Contains(view.ReloadError, "не подтверждено") || strings.Contains(view.ReloadError, secret) {
					t.Fatalf("PUT ack timeout reloadError = %q", view.ReloadError)
				}
			} else if !strings.Contains(view.ReloadError, reloadHiddenDetails) || strings.Contains(view.ReloadError, secret) {
				t.Fatalf("PUT ack timeout reloadError при неполном инвентаре = %q", view.ReloadError)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("PUT ack timeout сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("PUT ack timeout вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R11 #1 (b): durability-предупреждение на PUT не ходит в OpenBao/Resolve.
func TestP6R11PutReloadDurabilityNoOpenBao(t *testing.T) {
	const varName = "P6_R11_PUT_DUR_VAR"
	const secret = "p6r11putdurval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			stub := newP6R10BaoStub(t, "")
			e := newEnv(t, AuthOptions{Off: true})
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			p6R11PrepareInventory(t, e, varName, complete)
			p6R10AttachBao(e.m.sec, stub.url)
			prevWrite := writeAtomic
			writeAtomic = func(path string, body []byte) error {
				if err := atomicfile.WriteNoSync(path, body); err != nil {
					return err
				}
				if strings.HasSuffix(path, "servers.json") {
					return &atomicfile.CommittedError{Err: errors.New("injected durability " + secret)}
				}
				return nil
			}
			t.Cleanup(func() { writeAtomic = prevWrite })
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, 2*time.Second, "PUT durability", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
			})
			view, failed := p6R11ReadView(t, w, false)
			if len(failed) != 0 {
				t.Fatalf("неожиданный failed: %v", failed)
			}
			if complete {
				if !strings.Contains(view.DurabilityError, "durability") || !strings.Contains(view.DurabilityError, "***") || strings.Contains(view.DurabilityError, secret) {
					t.Fatalf("PUT durabilityError = %q", view.DurabilityError)
				}
			} else if !strings.Contains(view.DurabilityError, reloadHiddenDetails) || strings.Contains(view.DurabilityError, secret) {
				t.Fatalf("PUT durabilityError при неполном инвентаре = %q", view.DurabilityError)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("PUT durability сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("PUT durability вызвал Resolve %d раз, ждали 0", got)
			}
			p6R11ConfigHasRaw(t, e, id, varName, secret)
		})
	}
}

// R11 #1: ошибка reloadSetView и отказ RestartSet на PUT не зовут setSecrets.
func TestP6R11PutErrorAndRestartFailureUseSnapshotInventory(t *testing.T) {
	const varName = "P6_R11_PUT_FAIL_VAR"
	const secret = "p6r11putfailval"
	for _, mode := range []string{"reload-error", "restart-failure"} {
		for _, complete := range []bool{false, true} {
			name := mode + "-incomplete"
			if complete {
				name = mode + "-complete"
			}
			t.Run(name, func(t *testing.T) {
				stub := newP6R10BaoStub(t, "")
				e := newEnv(t, AuthOptions{Off: true})
				id := p6R11SetupSet(t, e, varName, secret)
				p6R11Start(t, e, id)
				p6R11PrepareInventory(t, e, varName, complete)
				p6R10AttachBao(e.m.sec, stub.url)
				calls := p6R11ResetResolve(t)

				var body map[string]any
				var restore func()
				if mode == "reload-error" {
					prevWrite := writeAtomic
					writeAtomic = func(string, []byte) error { return errors.New("disk full " + secret) }
					restore = func() { writeAtomic = prevWrite }
					body = map[string]any{"description": "changed"}
				} else {
					failRestart(t, e)
					body = map[string]any{"port": freePort(t, e.m.store.Set(id).Port)}
				}
				if restore != nil {
					t.Cleanup(restore)
				}

				w := p6R11DoBounded(t, 2*time.Second, "PUT "+mode, stub, func() *httptest.ResponseRecorder {
					return e.do(t, http.MethodPut, "/api/sets/"+id, body)
				})
				_, failed := p6R11ReadView(t, w, false)
				msg := failed[id]
				if complete {
					if strings.Contains(msg, secret) {
						t.Fatalf("%s failed содержит секрет: %q", mode, msg)
					}
					if mode == "reload-error" {
						if !strings.Contains(msg, "***") || !strings.Contains(msg, "disk full") {
							t.Fatalf("%s failed = %q, ждали скрабленный текст", mode, msg)
						}
					} else if !strings.Contains(msg, "менеджер остановлен") {
						t.Fatalf("%s failed = %q, ждали причину остановки", mode, msg)
					}
				} else if !strings.Contains(msg, reloadHiddenDetails) || strings.Contains(msg, secret) {
					t.Fatalf("%s failed при неполном инвентаре = %q", mode, msg)
				}
				if got := stub.requests.Load(); got != 0 {
					t.Fatalf("PUT %s сходил в OpenBao %d раз, ждали 0", mode, got)
				}
				if got := calls(); got != 0 {
					t.Fatalf("PUT %s вызвал Resolve %d раз, ждали 0", mode, got)
				}
			})
		}
	}
}

// R11 #1 (c): одобрение скилла и выдача ключа идут через reloadSetView и не
// зовут Resolve/OpenBao на ошибке процесса.
func TestP6R11SkillAndKeyReloadUseSnapshotInventory(t *testing.T) {
	for _, mode := range []string{"skill", "key"} {
		for _, complete := range []bool{false, true} {
			name := mode + "-incomplete"
			if complete {
				name = mode + "-complete"
			}
			t.Run(name, func(t *testing.T) {
				const secret = "p6r11skillkeyval"
				varName := "P6_R11_SKILL_KEY_VAR"
				stub := newP6R10BaoStub(t, "")
				e := newEnv(t, AuthOptions{Off: true})
				id := p6R11SetupSet(t, e, varName, secret)
				p6R11Start(t, e, id)
				p6R11PrepareInventory(t, e, varName, complete)
				p6R10AttachBao(e.m.sec, stub.url)
				if mode == "skill" {
					writePendingSkill(t, e, id, "a", "sk")
				}
				prevReason := reloadUnsupportedReason
				reloadUnsupportedReason = func() string { return "отказ: " + secret }
				t.Cleanup(func() { reloadUnsupportedReason = prevReason })
				calls := p6R11ResetResolve(t)

				var msg string
				if mode == "skill" {
					w := p6R11DoBounded(t, 2*time.Second, "skills approve", stub, func() *httptest.ResponseRecorder {
						return e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "a", "skill": "sk"})
					})
					status(t, w, http.StatusOK)
					var got struct {
						ReloadError string `json:"reloadError"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
						t.Fatalf("ответ skills approve не разобран: %v", err)
					}
					msg = got.ReloadError
				} else {
					w := p6R11DoBounded(t, 2*time.Second, "key issue", stub, func() *httptest.ResponseRecorder {
						return e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", map[string]any{"label": "ci"})
					})
					if w.Code != http.StatusOK {
						t.Fatalf("выдача ключа: код %d (тело скрыто)", w.Code)
					}
					var got struct {
						ReloadError  string `json:"reloadError"`
						RestartError string `json:"restartError"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
						t.Fatalf("ответ выдачи ключа не разобран: %v", err)
					}
					if got.ReloadError != got.RestartError {
						t.Fatalf("reloadError/restartError разошлись")
					}
					msg = got.ReloadError
				}
				if complete {
					if !strings.Contains(msg, "***") || strings.Contains(msg, secret) {
						t.Fatalf("%s reloadError не скраблен: %q", mode, msg)
					}
				} else if !strings.Contains(msg, reloadHiddenDetails) || strings.Contains(msg, secret) {
					t.Fatalf("%s reloadError при неполном инвентаре: %q", mode, msg)
				}
				if got := stub.requests.Load(); got != 0 {
					t.Fatalf("%s reload сходил в OpenBao %d раз, ждали 0", mode, got)
				}
				if got := calls(); got != 0 {
					t.Fatalf("%s reload вызвал Resolve %d раз, ждали 0", mode, got)
				}
				p6R11ConfigHasRaw(t, e, id, varName, secret)
			})
		}
	}
}

// R11 #1 (d): успешный reload работающего набора и правка остановленного не
// вызывают Resolve/OpenBao.
func TestP6R11PutReloadSuccessNoResolve(t *testing.T) {
	const varName = "P6_R11_PUT_OK_VAR"
	const secret = "p6r11putokval"
	t.Run("running", func(t *testing.T) {
		stub := newP6R10BaoStub(t, "")
		e := newEnv(t, AuthOptions{Off: true})
		id := p6R11SetupSet(t, e, varName, secret)
		p6R11Start(t, e, id)
		if _, err := e.m.sec.local.delete(varName); err != nil {
			t.Fatalf("env.json delete: %v", err)
		}
		e.m.sec.cacheDrop(varName)
		p6R10AttachBao(e.m.sec, stub.url)
		calls := p6R11ResetResolve(t)
		w := p6R11DoBounded(t, 2*time.Second, "PUT success", stub, func() *httptest.ResponseRecorder {
			return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
		})
		view, failed := p6R11ReadView(t, w, false)
		if reloadUnsupportedReason() != "" {
			if len(failed) != 0 || !strings.Contains(view.ReloadError, reloadHiddenDetails) || strings.Contains(view.ReloadError, secret) || view.DurabilityError != "" {
				t.Fatalf("PUT running без reload: failed=%v reload=%q durability=%q", failed, view.ReloadError, view.DurabilityError)
			}
		} else if len(failed) != 0 || view.ReloadError != "" || view.DurabilityError != "" {
			t.Fatalf("успешный PUT вернул ошибку: failed=%v reload=%q durability=%q", failed, view.ReloadError, view.DurabilityError)
		}
		if stub.requests.Load() != 0 || calls() != 0 {
			t.Fatalf("успешный PUT ходил в OpenBao/Resolve: requests=%d resolve=%d", stub.requests.Load(), calls())
		}
		p6R11ConfigHasRaw(t, e, id, varName, secret)
	})
	t.Run("stopped", func(t *testing.T) {
		stub := newP6R10BaoStub(t, "")
		e := newEnv(t, AuthOptions{Off: true})
		id := p6R11SetupSet(t, e, varName, "")
		e.m.sec.cacheDrop(varName)
		p6R10AttachBao(e.m.sec, stub.url)
		calls := p6R11ResetResolve(t)
		w := p6R11DoBounded(t, 2*time.Second, "PUT stopped", stub, func() *httptest.ResponseRecorder {
			return e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "changed"})
		})
		_, failed := p6R11ReadView(t, w, false)
		if len(failed) != 0 {
			t.Fatalf("остановленный PUT вернул failed: %v", failed)
		}
		if stub.requests.Load() != 0 || calls() != 0 {
			t.Fatalf("остановленный PUT ходил в OpenBao/Resolve: requests=%d resolve=%d", stub.requests.Load(), calls())
		}
	})
}

// R11 #2: остановленный и работающий reload не пишет сырой durability/error в
// лог: при неполном инвентаре только hidden-причина, при полном — скрабленный
// текст без секрета.
func TestP6R11ReloadLogsScrubSecrets(t *testing.T) {
	const varName = "P6_R11_LOG_VAR"
	const secret = "p6r11logsecret"
	for _, running := range []bool{false, true} {
		for _, complete := range []bool{false, true} {
			for _, mode := range []string{"write", "durability"} {
				name := "stopped"
				if running {
					name = "running"
				}
				if complete {
					name += "-complete"
				} else {
					name += "-incomplete"
				}
				name += "-" + mode
				t.Run(name, func(t *testing.T) {
					buf, log := phase2BufferLog(t)
					e := newEnvLog(t, AuthOptions{Off: true}, log)
					stub := newP6R10BaoStub(t, "")
					// Для старта работающего набора значение обязано быть
					// локально; после старта неполный инвентарь удаляет его.
					id := p6R11SetupSet(t, e, varName, secret)
					if running {
						p6R11Start(t, e, id)
					}
					p6R11PrepareInventory(t, e, varName, complete)
					p6R10AttachBao(e.m.sec, stub.url)
					shortenReloadBudget(t, 800*time.Millisecond)
					prevWrite := writeAtomic
					if mode == "write" {
						writeAtomic = func(string, []byte) error { return errors.New("disk full " + secret) }
					} else {
						writeAtomic = func(path string, body []byte) error {
							if err := atomicfile.WriteNoSync(path, body); err != nil {
								return err
							}
							if strings.HasSuffix(path, "servers.json") {
								return &atomicfile.CommittedError{Err: errors.New("injected durability " + secret + " disk full")}
							}
							return nil
						}
					}
					t.Cleanup(func() { writeAtomic = prevWrite })
					calls := p6R11ResetResolve(t)

					w := p6R11DoBounded(t, 2*time.Second, "POST reload "+name, stub, func() *httptest.ResponseRecorder {
						return e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
					})
					body := w.Body.String()
					logged := buf.String()
					if mode == "write" {
						status(t, w, http.StatusInternalServerError)
						if complete {
							if !strings.Contains(body, "***") || !strings.Contains(logged, "***") || !strings.Contains(logged, "disk full") {
								t.Fatalf("complete write-ошибка не скраблена: body=%q log=%q", body, logged)
							}
						} else if !strings.Contains(body, reloadHiddenDetails) || !strings.Contains(logged, reloadHiddenDetails) {
							t.Fatalf("incomplete write-ошибка не скрыта: body=%q log=%q", body, logged)
						}
					} else {
						status(t, w, http.StatusOK)
						got := decode[map[string]any](t, w)
						msg, _ := got["durabilityError"].(string)
						if complete {
							if !strings.Contains(msg, "durability") || !strings.Contains(msg, "***") || !strings.Contains(logged, "***") {
								t.Fatalf("complete durability не скраблена: msg=%q log=%q", msg, logged)
							}
						} else if !strings.Contains(msg, reloadHiddenDetails) || !strings.Contains(logged, reloadHiddenDetails) {
							t.Fatalf("incomplete durability не скрыта: msg=%q log=%q", msg, logged)
						}
					}
					if strings.Contains(body, secret) || strings.Contains(logged, secret) {
						t.Fatal("секрет утёк в ответ или лог")
					}
					if !complete {
						if strings.Contains(body, "disk full") || strings.Contains(logged, "disk full") || strings.Contains(body, "injected") || strings.Contains(logged, "injected") {
							t.Fatalf("сырой текст утёк при неполном инвентаре: body=%q log=%q", body, logged)
						}
					}
					if got := stub.requests.Load(); got != 0 {
						t.Fatalf("reload с логом сходил в OpenBao %d раз, ждали 0", got)
					}
					if got := calls(); got != 0 {
						t.Fatalf("reload с логом вызвал Resolve %d раз, ждали 0", got)
					}
					if mode == "durability" {
						p6R11ConfigHasRaw(t, e, id, varName, secret)
					}
				})
			}
		}
	}
}

// R11 #1 (keys): durability-предупреждение отзыва ключа тоже не зовёт
// Resolve/OpenBao под замком набора.
func TestP6R11KeyRevokeDurabilityUsesSnapshotInventory(t *testing.T) {
	const varName = "P6_R11_REVOKE_DUR_VAR"
	const secret = "p6r11revokedurval"
	for _, complete := range []bool{false, true} {
		name := "incomplete"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			stub := newP6R10BaoStub(t, "")
			id := p6R11SetupSet(t, e, varName, secret)
			p6R11Start(t, e, id)
			second := issueExtraKey(t, e, id)
			p6R11PrepareInventory(t, e, varName, complete)
			p6R10AttachBao(e.m.sec, stub.url)
			// Явный отказ durability только на первой записи (отзыв ключа);
			// последующий Stop на Windows пишет lastState и должен пройти.
			durabilityInjected := false
			restore := registry.SetWriteAtomicForTest(func(path string, body []byte) error {
				if err := atomicfile.WriteNoSync(path, body); err != nil {
					return err
				}
				if durabilityInjected || strings.HasSuffix(path, ".bak") {
					return nil
				}
				durabilityInjected = true
				return &atomicfile.CommittedError{Err: errors.New("durability " + secret)}
			})
			t.Cleanup(restore)
			calls := p6R11ResetResolve(t)

			w := p6R11DoBounded(t, 2*time.Second, "key revoke durability", stub, func() *httptest.ResponseRecorder {
				return e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+second, nil)
			})
			status(t, w, http.StatusOK)
			got := decode[struct {
				Stopped         bool   `json:"stopped"`
				DurabilityError string `json:"durabilityError"`
			}](t, w)
			if reloadUnsupportedReason() != "" {
				if !got.Stopped {
					t.Fatal("отзыв ключа на платформе без reload не остановил набор")
				}
			} else if got.Stopped {
				t.Fatal("отзыв одного из двух ключей остановил набор")
			}
			logged := buf.String()
			if complete {
				if !strings.Contains(got.DurabilityError, "durability") || !strings.Contains(got.DurabilityError, "***") || strings.Contains(got.DurabilityError, secret) || strings.Contains(logged, secret) {
					t.Fatalf("durability отзыва не скраблена: msg=%q log=%q", got.DurabilityError, logged)
				}
			} else if !strings.Contains(got.DurabilityError, reloadHiddenDetails) || strings.Contains(got.DurabilityError, secret) || strings.Contains(logged, secret) || strings.Contains(logged, "durability ***") {
				t.Fatalf("durability отзыва не скрыта: msg=%q log=%q", got.DurabilityError, logged)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("отзыв ключа с durability сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls(); got != 0 {
				t.Fatalf("отзыв ключа с durability вызвал Resolve %d раз, ждали 0", got)
			}
		})
	}
}
