package manager

import (
	"bytes"
	"context"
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
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// p6R8SlowWrite держит Store.mu медленной записью реестра через тестовый шов
// атомарной записи, пока тест не отпустит release. start можно звать из хука
// handler-а; waitEntered подтверждает, что Store.mu уже занят.
type p6R8SlowWrite struct {
	start     func()
	entered   chan struct{}
	releaseCh chan struct{}
	done      chan error
	once      sync.Once
}

func newP6R8SlowWrite(t *testing.T, e *env, id string) *p6R8SlowWrite {
	t.Helper()
	set := e.m.store.Set(id)
	if set == nil || len(set.Keys) == 0 {
		t.Fatalf("набор %s без ключа для медленной записи", id)
	}
	keyID := set.Keys[0].ID
	sw := &p6R8SlowWrite{
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
		done:      make(chan error, 1),
	}
	var enteredOnce sync.Once
	restore := registry.SetWriteAtomicForTest(func(path string, body []byte) error {
		if err := atomicfile.WriteNoSync(path, body); err != nil {
			return err
		}
		enteredOnce.Do(func() { close(sw.entered) })
		<-sw.releaseCh
		return nil
	})
	t.Cleanup(restore)
	t.Cleanup(sw.release)
	sw.start = func() {
		go func() {
			sw.done <- e.m.store.SetKeyNote(id, keyID, "slow")
		}()
	}
	return sw
}

func (sw *p6R8SlowWrite) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-sw.entered:
	case <-time.After(5 * time.Second):
		t.Error("медленная запись реестра не заняла Store.mu за 5 с")
	}
}

func (sw *p6R8SlowWrite) release() {
	sw.once.Do(func() { close(sw.releaseCh) })
}

func (sw *p6R8SlowWrite) waitDone(t *testing.T) {
	t.Helper()
	select {
	case err := <-sw.done:
		if err != nil {
			t.Fatalf("медленная запись реестра: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("медленная запись реестра не завершилась после release")
	}
}

func p6R8WaitReload(t *testing.T, done <-chan *httptest.ResponseRecorder, sw *p6R8SlowWrite, limit time.Duration, what string) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case w := <-done:
		return w
	case <-time.After(limit):
		sw.release()
		sw.waitDone(t)
		t.Fatal(what)
		return nil
	}
}

func p6R8ConfigUnchanged(t *testing.T, path string, before []byte, beforeErr error) {
	t.Helper()
	after, err := os.ReadFile(path)
	if beforeErr != nil {
		if !os.IsNotExist(err) {
			t.Fatalf("конфиг %s появился при отказе reload: %v", filepath.Base(path), err)
		}
		return
	}
	if err != nil {
		t.Fatalf("конфиг %s пропал после отказа reload: %v", filepath.Base(path), err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("конфиг %s изменён при отказе reload", filepath.Base(path))
	}
}

// R8 #1a: Store.mu занят ПОСЛЕ первого снимка (хук перед замком набора), но
// до свежего снимка. Остановленный reload обязан вернуть ограниченный 500 с
// причиной дедлайна ДО освобождения писателя, не меняя конфиг и не трогая
// SIGHUP; путь ошибки не перечитывает реестр через setSecrets.
func TestP6R8ReloadLateStoreReadBoundedBeforeFreshSnapshot(t *testing.T) {
	const budget = 250 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, beforeErr := os.ReadFile(configPath)

	sw := newP6R8SlowWrite(t, e, id)
	prevHook := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadBeforeLockHook = prevHook })

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	w := p6R8WaitReload(t, done, sw, budget+900*time.Millisecond, "reload завис на втором чтении реестра дольше reloadBudget")
	elapsed := time.Since(started)
	// Писатель всё ещё держит Store.mu: ответ обязан прийти до release.
	sw.release()
	sw.waitDone(t)

	if elapsed > budget+900*time.Millisecond {
		t.Fatalf("reload ждал Store.mu %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload под Store.mu на втором снимке = %d, ждали 500 по дедлайну: %s", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	if !strings.Contains(body, "deadline") && !strings.Contains(body, "дедлайн") {
		t.Fatalf("ответ 500 без причины дедлайна: %s", w.Body.String())
	}
	p6R8ConfigUnchanged(t, configPath, before, beforeErr)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ reload создал reload.request: %v", err)
	}
}

// R8 #1b-stopped: свежий снимок set+servers уже получен, затем Store.mu занят.
// Остановленный reload не имеет права снова ждать Store.mu за списком
// серверов: конфиг пишется из снимка, ответ 200 приходит до release.
func TestP6R8ReloadStoppedDoesNotRereadServersAfterFreshSnapshot(t *testing.T) {
	const budget = 500 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)

	sw := newP6R8SlowWrite(t, e, id)
	prevHook := setReloadAfterFreshHook
	setReloadAfterFreshHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadAfterFreshHook = prevHook })

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	w := p6R8WaitReload(t, done, sw, budget+900*time.Millisecond, "остановленный reload ждал Store.Servers после свежего снимка")
	// Ответ пришёл, пока писатель ещё держит Store.mu.
	sw.release()
	sw.waitDone(t)

	if w.Code != http.StatusOK {
		t.Fatalf("остановленный reload под занятым Store.mu = %d, ждали 200 из снимка: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"reloaded":false`) {
		t.Fatalf("ответ остановленного reload без reloaded=false: %s", w.Body.String())
	}
}

// R8 #1b-running: после свежего снимка Store.mu занят писателем; работающий
// reload перечитывает снимок в Runtime.Reload под тем же дедлайном и обязан
// вернуть ограниченный 500 до release, не написав конфиг и не послав SIGHUP.
func TestP6R8ReloadRunningRuntimeRereadRespectsBudget(t *testing.T) {
	requirePOSIX(t, "живой набор и SIGHUP")
	const budget = 350 * time.Millisecond
	e := newEnvCLI(t, realCLI(t))
	e.addServer(t, "a")
	id := e.addSet(t, "live", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("servers.json запущенного набора: %v", err)
	}

	sw := newP6R8SlowWrite(t, e, id)
	prevHook := setReloadAfterFreshHook
	setReloadAfterFreshHook = func(hookID string) {
		if hookID != id {
			return
		}
		sw.start()
		sw.waitEntered(t)
	}
	t.Cleanup(func() { setReloadAfterFreshHook = prevHook })

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	w := p6R8WaitReload(t, done, sw, budget+1000*time.Millisecond, "работающий reload завис на перечитывании снимка дольше reloadBudget")
	elapsed := time.Since(started)
	// Писатель ещё держит Store.mu: ранний ответ доказывает отсутствие позднего чтения.
	sw.release()
	sw.waitDone(t)

	if elapsed > budget+1000*time.Millisecond {
		t.Fatalf("работающий reload ждал Store.mu %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("работающий reload под Store.mu = %d, ждали ограниченный 500: %s", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	if !strings.Contains(body, "deadline") && !strings.Contains(body, "дедлайн") {
		t.Fatalf("ответ работающего reload без причины дедлайна: %s", w.Body.String())
	}
	p6R8ConfigUnchanged(t, configPath, before, nil)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ работающего reload создал reload.request: %v", err)
	}
}

func p6R8OAuthSession(ctx context.Context) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, ct, nil)
}

// R8 #4: вход привязан к Set.Instance. Старый вход, задержанный до
// DELETE→CREATE, не пишет oauth.json в каталог нового экземпляра и не
// перезапускает его; новый набор не получает старую OAuth-учётку.
func TestP6R8OAuthLoginBoundToSetInstance(t *testing.T) {
	const remoteURL = "http://127.0.0.1:1/mcp"
	for _, tc := range []struct {
		name      string
		saveToken bool
	}{
		{"stale-save-and-restart", true},
		{"stale-restart", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			saveResult := make(chan error, 1)
			clientResult := make(chan error, 1)
			prevConnect := authorizeConnect
			authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
				close(entered)
				<-release
				if tc.saveToken {
					key := oauth.Key(srv.Name, srv.URL)
					saveErr := conn.Store.Save(key, &oauth2.Token{AccessToken: "old-account-token", TokenType: "Bearer"})
					clientErr := conn.Store.SaveClient(key, oauth.ClientInfo{ClientID: "old-client", TokenURL: "http://127.0.0.1:1/token"})
					saveResult <- saveErr
					clientResult <- clientErr
					if saveErr != nil {
						return nil, saveErr
					}
					if clientErr != nil {
						return nil, clientErr
					}
				} else {
					saveResult <- nil
				}
				return p6R8OAuthSession(ctx)
			}
			t.Cleanup(func() { authorizeConnect = prevConnect })

			done := make(chan uint64, 1)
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
				t.Fatal("вход не дошёл до authorizeConnect за 5 с")
			}

			status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
			if newID := e.addSet(t, "oauthset", "remote"); newID != id {
				t.Fatalf("пересозданный набор получил id %q, ждали %q", newID, id)
			}
			newSet := e.m.store.Set(id)
			if newSet == nil || newSet.Instance == oldInstance {
				t.Fatalf("новый набор не сменил Instance: old=%d new=%+v", oldInstance, newSet)
			}
			w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
			status(t, w, http.StatusOK)
			before := decode[RuntimeStatus](t, w)
			if !before.Running || before.PID == 0 {
				t.Fatalf("новый набор не запущен: %+v", before)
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
			select {
			case err := <-saveResult:
				if tc.saveToken && !errors.Is(err, errOAuthStaleInstance) {
					t.Fatalf("запись токена старым входом = %v, ждали errOAuthStaleInstance", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("authorizeConnect не сообщил результат записи токена")
			}
			if tc.saveToken {
				select {
				case err := <-clientResult:
					if !errors.Is(err, errOAuthStaleInstance) {
						t.Fatalf("запись клиента старым входом = %v, ждали errOAuthStaleInstance", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("authorizeConnect не сообщил результат записи клиента")
				}
			}

			oauthPath := filepath.Join(e.dir, "sets", id, "oauth.json")
			if _, err := os.Stat(oauthPath); !os.IsNotExist(err) {
				t.Fatalf("старый вход записал oauth.json в новый набор: %v", err)
			}
			clientsPath := filepath.Join(e.dir, "sets", id, "oauth-clients.json")
			if _, err := os.Stat(clientsPath); !os.IsNotExist(err) {
				t.Fatalf("старый вход записал oauth-clients.json в новый набор: %v", err)
			}
			store, err := oauth.OpenStore(filepath.Join(e.dir, "sets", id))
			if err != nil {
				t.Fatalf("oauth.OpenStore нового набора: %v", err)
			}
			if tok, ok := store.Load(oauth.Key("remote", remoteURL)); ok || tok != nil {
				t.Fatalf("новый набор получил старый OAuth-токен: %+v", tok)
			}
			if info, ok := store.LoadClient(oauth.Key("remote", remoteURL)); ok {
				t.Fatalf("новый набор получил старого OAuth-клиента: %+v", info)
			}
			after := e.m.rt.status(newSet)
			if !after.Running || after.PID != before.PID || after.StartedAt != before.StartedAt {
				t.Fatalf("старый вход перезапустил новый набор: было %+v, стало %+v", before, after)
			}
			if flow := e.m.flowView(authKey(id, "remote")); flow.State != "error" {
				t.Fatalf("состояние старого входа = %+v, ждали error", flow)
			}
		})
	}
}
