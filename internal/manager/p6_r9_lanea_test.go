package manager

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func p6R9CountSecrets(t *testing.T) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	prev := secretsResolveHook
	secretsResolveHook = func([]string) { calls.Add(1) }
	t.Cleanup(func() { secretsResolveHook = prev })
	return &calls
}

// R9 #3: успешный reload (остановленного и работающего набора) не резолвит
// секреты: прежний безусловный Resolve под per-set lock ходил в OpenBao даже
// когда ошибки для маскировки не было.
func TestP6R9ReloadSuccessDoesNotResolveSecrets(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "reload", "a")
		calls := p6R9CountSecrets(t)
		calls.Store(0)

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
		status(t, w, http.StatusOK)
		if !strings.Contains(w.Body.String(), `"reloaded":false`) {
			t.Fatalf("ответ остановленного reload без reloaded=false: %s", w.Body.String())
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("успешный остановленный reload вызвал Resolve %d раз, ждали 0", got)
		}
	})
	t.Run("running", func(t *testing.T) {
		requirePOSIX(t, "живой набор и SIGHUP")
		e := newEnvCLI(t, realCLI(t))
		e.addServer(t, "a")
		id := e.addSet(t, "live", "a")
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		calls := p6R9CountSecrets(t)
		calls.Store(0)

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
		status(t, w, http.StatusOK)
		got := decode[struct {
			Reloaded bool `json:"reloaded"`
		}](t, w)
		if !got.Reloaded {
			t.Fatalf("работающий reload не применён: %s", w.Body.String())
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("успешный работающий reload вызвал Resolve %d раз, ждали 0", got)
		}
	})
}

// R9 #3 + proctor #3: ветка !locked (per-set замок держится дольше
// reloadBudget) при занятом Store.mu обязана вернуть ограниченный 500 до
// освобождения писателя, не меняя конфиг и не перечитывая ни реестр, ни
// секреты.
func TestP6R9ReloadLockTimeoutBoundedWithoutRegistryOrSecretsReread(t *testing.T) {
	const budget = 250 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, beforeErr := os.ReadFile(configPath)

	sw := newP6R8SlowWrite(t, e, id)
	calls := p6R9CountSecrets(t)

	l := e.m.rt.SetLock(id)
	lockEntered := make(chan struct{})
	releaseLock := make(chan struct{})
	lockDone := make(chan struct{})
	go func() {
		l.Lock()
		close(lockEntered)
		<-releaseLock
		l.Unlock()
		close(lockDone)
	}()
	select {
	case <-lockEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("не удалось занять per-set замок для теста")
	}
	var releaseOnce sync.Once
	releaseSetLock := func() {
		releaseOnce.Do(func() { close(releaseLock) })
		<-lockDone
	}
	t.Cleanup(releaseSetLock)

	prevHook := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadBeforeLockHook = prevHook })
	calls.Store(0)

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(budget + 900*time.Millisecond):
		sw.release()
		sw.waitDone(t)
		releaseSetLock()
		t.Fatal("reload завис в ветке !locked дольше reloadBudget; писатель всё ещё держит Store.mu")
	}
	elapsed := time.Since(started)
	// Писатель ещё держит Store.mu: ранний ответ доказывает, что ветка !locked
	// не перечитывала ни реестр, ни секреты через Store.mu.
	sw.release()
	sw.waitDone(t)
	releaseSetLock()

	if elapsed > budget+900*time.Millisecond {
		t.Fatalf("reload в ветке !locked ждал %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload при занятом per-set замке = %d, ждали ограниченный 500: %s", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	if !strings.Contains(body, "deadline") && !strings.Contains(body, "дедлайн") {
		t.Fatalf("ответ 500 ветки !locked без причины дедлайна: %s", w.Body.String())
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("ветка !locked разрешила секреты %d раз, ждали 0", got)
	}
	p6R8ConfigUnchanged(t, configPath, before, beforeErr)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ reload создал reload.request: %v", err)
	}
}

// R9 #3: чистый дедлайн свежего снимка (freshErr) тоже не резолвит секреты.
func TestP6R9ReloadFreshTimeoutDoesNotResolveSecrets(t *testing.T) {
	const budget = 250 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, beforeErr := os.ReadFile(configPath)

	sw := newP6R8SlowWrite(t, e, id)
	calls := p6R9CountSecrets(t)
	prevHook := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadBeforeLockHook = prevHook })
	calls.Store(0)

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(budget + 900*time.Millisecond):
		sw.release()
		sw.waitDone(t)
		t.Fatal("reload завис на свежем снимке дольше reloadBudget")
	}
	elapsed := time.Since(started)
	sw.release()
	sw.waitDone(t)

	if elapsed > budget+900*time.Millisecond {
		t.Fatalf("reload waited %s on fresh snapshot при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload на дедлайне свежего снимка = %d, ждали 500: %s", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	if !strings.Contains(body, "deadline") && !strings.Contains(body, "дедлайн") {
		t.Fatalf("ответ 500 freshErr без причины дедлайна: %s", w.Body.String())
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("freshErr разрешил секреты %d раз, ждали 0", got)
	}
	p6R8ConfigUnchanged(t, configPath, before, beforeErr)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ reload создал reload.request: %v", err)
	}
}

// R9 #3: ошибка записи конфигурации маскируется секретами из уже полученного
// снимка, а не через Store.Server: занятый Store.mu не задерживает ответ.
// R10 #3: инвентарь берётся без Resolve/OpenBao, поэтому счётчик Resolve = 0.
func TestP6R9ReloadWriteErrorScrubsFromSnapshot(t *testing.T) {
	const budget = 300 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, beforeErr := os.ReadFile(configPath)

	prevWrite := writeAtomic
	writeAtomic = func(string, []byte) error { return errors.New("disk full") }
	t.Cleanup(func() { writeAtomic = prevWrite })
	sw := newP6R8SlowWrite(t, e, id)
	calls := p6R9CountSecrets(t)
	prevHook := setReloadAfterFreshHook
	setReloadAfterFreshHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadAfterFreshHook = prevHook })
	calls.Store(0)

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(budget + 1200*time.Millisecond):
		sw.release()
		sw.waitDone(t)
		t.Fatal("ошибка записи reload ждала Store.mu вместо снимка секретов")
	}
	elapsed := time.Since(started)
	sw.release()
	sw.waitDone(t)

	if elapsed > budget+1200*time.Millisecond {
		t.Fatalf("reload с ошибкой записи ждал %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload с ошибкой записи = %d, ждали 500: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "disk full") {
		t.Fatalf("ответ без причины ошибки записи: %s", w.Body.String())
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("ошибка записи reload вызвала Resolve %d раз, ждали 0 (только локальный кэш)", got)
	}
	p6R8ConfigUnchanged(t, configPath, before, beforeErr)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ reload создал reload.request: %v", err)
	}
}

// R9 #4: запоздалый вход, задержанный ДО открытия oauth.Store, не должен
// пересоздавать каталог sets/<id> после DELETE (ни для удалённого, ни для
// пересозданного набора): проверка Instance идёт до oauth.OpenStore.
func TestP6R9OAuthStaleBeforeOpenDoesNotCreateDir(t *testing.T) {
	const remoteURL = "http://127.0.0.1:1/mcp"
	for _, recreate := range []bool{false, true} {
		name := "deleted"
		if recreate {
			name = "recreated"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Off: true})
			status(t, e.do(t, http.MethodPost, "/api/servers", map[string]any{
				"name": "remote", "transport": "http", "url": remoteURL, "enabled": true,
			}), http.StatusCreated)
			id := e.addSet(t, "oauthset", "remote")
			oldSet := e.m.store.Set(id)
			if oldSet == nil || oldSet.Instance == 0 {
				t.Fatalf("старый набор без Instance: %+v", oldSet)
			}
			oldInstance := oldSet.Instance

			entered := make(chan struct{})
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			prevBeforeOpen := authorizeBeforeOpenHook
			authorizeBeforeOpenHook = func(setID string, instance uint64) {
				if setID == id && instance == oldInstance {
					close(entered)
					<-release
				}
			}
			t.Cleanup(func() { authorizeBeforeOpenHook = prevBeforeOpen })

			done := make(chan uint64, 2)
			prevDone := authorizeDoneHook
			authorizeDoneHook = func(setID string, instance uint64) {
				if setID == id {
					done <- instance
				}
			}
			t.Cleanup(func() { authorizeDoneHook = prevDone })

			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/remote/authorize", nil)
			if w.Code != http.StatusAccepted {
				t.Fatalf("POST authorize: код %d, ждали 202: %s", w.Code, w.Body.String())
			}
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("вход не дошёл до хука перед OpenStore за 5 с")
			}

			status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
			setDir := filepath.Join(e.dir, "sets", id)
			if _, err := os.Stat(setDir); !os.IsNotExist(err) {
				t.Fatalf("после DELETE каталог sets/%s остался: %v", id, err)
			}
			var newInstance uint64
			if recreate {
				if newID := e.addSet(t, "oauthset", "remote"); newID != id {
					t.Fatalf("пересозданный набор получил id %q, ждали %q", newID, id)
				}
				if _, err := os.Stat(setDir); !os.IsNotExist(err) {
					t.Fatalf("CREATE пересоздал каталог sets/%s до входа: %v", id, err)
				}
				newSet := e.m.store.Set(id)
				if newSet == nil || newSet.Instance == oldInstance {
					t.Fatalf("новый набор не сменил Instance: old=%d new=%+v", oldInstance, newSet)
				}
				newInstance = newSet.Instance
			}

			unblock()
			select {
			case gotInstance := <-done:
				if gotInstance != oldInstance {
					t.Fatalf("завершился вход экземпляра %d, ждали старый %d", gotInstance, oldInstance)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("старый вход не завершился после release за 5 с")
			}
			if _, err := os.Stat(setDir); !os.IsNotExist(err) {
				t.Fatalf("запоздалый вход старого экземпляра пересоздал каталог sets/%s после DELETE: %v", id, err)
			}
			flow := e.m.flowView(authKey(id, "remote"))
			if flow.State != "error" || !strings.Contains(flow.Message, "пересоздан") {
				t.Fatalf("состояние старого входа = %+v, ждали error с причиной пересоздания", flow)
			}
			if recreate {
				w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
				status(t, w, http.StatusOK)
				got := decode[authFlow](t, w)
				if got.State != "idle" {
					t.Fatalf("статус нового набора после DELETE/CREATE = %+v, ждали idle", got)
				}
				if cur := e.m.store.Set(id); cur == nil || cur.Instance != newInstance {
					t.Fatalf("пересозданный набор изменился после старого входа: %+v", cur)
				}
			}
		})
	}
}

// R9 #4 + proctor #2: flow одного экземпляра не виден другому, а завершение
// старого входа не перезаписывает pending-состояние нового входа.
func TestP6R9OAuthFlowIsolatedAcrossInstances(t *testing.T) {
	const remoteURL = "http://127.0.0.1:1/mcp"
	e := newEnv(t, AuthOptions{Off: true})
	status(t, e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "remote", "transport": "http", "url": remoteURL, "enabled": true,
	}), http.StatusCreated)
	id := e.addSet(t, "oauthset", "remote")
	oldSet := e.m.store.Set(id)
	if oldSet == nil || oldSet.Instance == 0 {
		t.Fatalf("старый набор без Instance: %+v", oldSet)
	}
	oldInstance := oldSet.Instance

	oldEntered := make(chan struct{})
	newEntered := make(chan struct{})
	oldRelease := make(chan struct{})
	newRelease := make(chan struct{})
	var oldOnce, newOnce sync.Once
	releaseOld := func() { oldOnce.Do(func() { close(oldRelease) }) }
	releaseNew := func() { newOnce.Do(func() { close(newRelease) }) }
	t.Cleanup(releaseOld)
	t.Cleanup(releaseNew)

	var connects atomic.Int32
	prevConnect := authorizeConnect
	authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
		switch connects.Add(1) {
		case 1:
			close(oldEntered)
			<-oldRelease
			return nil, errors.New("old login failed")
		case 2:
			close(newEntered)
			<-newRelease
			return nil, errors.New("new login failed")
		default:
			return nil, errors.New("unexpected login")
		}
	}
	t.Cleanup(func() { authorizeConnect = prevConnect })

	done := make(chan uint64, 4)
	prevDone := authorizeDoneHook
	authorizeDoneHook = func(setID string, instance uint64) {
		if setID == id {
			done <- instance
		}
	}
	t.Cleanup(func() { authorizeDoneHook = prevDone })

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/remote/authorize", nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST authorize старого входа: код %d, ждали 202: %s", w.Code, w.Body.String())
	}
	select {
	case <-oldEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("старый вход не дошёл до authorizeConnect за 5 с")
	}

	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	if newID := e.addSet(t, "oauthset", "remote"); newID != id {
		t.Fatalf("пересозданный набор получил id %q, ждали %q", newID, id)
	}
	newSet := e.m.store.Set(id)
	if newSet == nil || newSet.Instance == oldInstance {
		t.Fatalf("новый набор не сменил Instance: old=%d new=%+v", oldInstance, newSet)
	}
	newInstance := newSet.Instance

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	if got := decode[authFlow](t, w); got.State != "idle" {
		t.Fatalf("статус нового набора после DELETE/CREATE = %+v, ждали idle", got)
	}

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/remote/authorize", nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST authorize нового входа: код %d, ждали 202: %s", w.Code, w.Body.String())
	}
	select {
	case <-newEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("новый вход не дошёл до authorizeConnect за 5 с")
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	if got := decode[authFlow](t, w); got.State != "pending" {
		t.Fatalf("статус нового набора перед завершением старого = %+v, ждали pending", got)
	}

	releaseOld()
	select {
	case gotInstance := <-done:
		if gotInstance != oldInstance {
			t.Fatalf("завершился вход экземпляра %d, ждали старый %d", gotInstance, oldInstance)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("старый вход не завершился после release за 5 с")
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	if got := decode[authFlow](t, w); got.State != "pending" {
		t.Fatalf("завершение старого входа перезаписало новый flow: %+v, ждали pending", got)
	}

	releaseNew()
	select {
	case gotInstance := <-done:
		if gotInstance != newInstance {
			t.Fatalf("завершился вход экземпляра %d, ждали новый %d", gotInstance, newInstance)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("новый вход не завершился после release за 5 с")
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	got := decode[authFlow](t, w)
	if got.State != "error" || !strings.Contains(got.Message, "new login failed") {
		t.Fatalf("статус нового входа после его завершения = %+v, ждали его error", got)
	}
}
