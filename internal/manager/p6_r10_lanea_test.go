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
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// p6R10BaoStub — локальный OpenBao, который считает запросы и блокирует GET до
// release: холодный Resolve обязан не дойти до сети и не ждать таймаут 5 с.
type p6R10BaoStub struct {
	url         string
	value       string // непустое — что вернёт OpenBao после release; иначе 500
	requests    atomic.Int64
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
}

func newP6R10BaoStub(t *testing.T, value string) *p6R10BaoStub {
	t.Helper()
	s := &p6R10BaoStub{
		value:   value,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.enteredOnce.Do(func() { close(s.entered) })
		select {
		case <-s.release:
		case <-r.Context().Done():
		}
		if s.value != "" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"data":{"value":"` + s.value + `"}}}`))
			return
		}
		http.Error(w, "unavailable", http.StatusInternalServerError)
	}))
	s.url = srv.URL
	t.Cleanup(func() {
		s.unblock()
		srv.Close()
	})
	return s
}

func (s *p6R10BaoStub) unblock() {
	s.releaseOnce.Do(func() { close(s.release) })
}

func p6R10AttachBao(sec *Secrets, url string) {
	sec.bao = &bao{addr: url, token: "p6r10tok", mount: "secret", prefix: "mcp", client: newBaoClient()}
}

// R10 #3 (a): ошибка записи reload с ${VAR} и холодным кэшем OpenBao не ходит
// в сеть: ответ 500 приходит до release стаба, запросов 0, сырое значение
// секрета не попадает в ответ, файлы не изменены.
func TestP6R10ReloadWriteErrorNoOpenBaoColdCache(t *testing.T) {
	const varName = "P6_R10_WRITE_BAO_VAR"
	const secret = "p6r10writeval"
	const budget = 300 * time.Millisecond
	stub := newP6R10BaoStub(t, secret)
	t.Setenv("BAO_ADDR", stub.url)
	t.Setenv("BAO_TOKEN", "p6r10tok")

	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
	id := e.addSet(t, "reload", "a")
	shortenReloadBudget(t, budget)
	configPath := filepath.Join(e.dir, "sets", id, "servers.json")
	before, beforeErr := os.ReadFile(configPath)

	prevWrite := writeAtomic
	writeAtomic = func(string, []byte) error { return errors.New("disk full") }
	t.Cleanup(func() { writeAtomic = prevWrite })
	calls := p6R9CountSecrets(t)
	calls.Store(0)

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(budget + 1200*time.Millisecond):
		stub.unblock()
		t.Fatal("ошибка записи reload ждала OpenBao/стаб вместо локального инвентаря")
	}
	elapsed := time.Since(started)
	// Стаб ещё не отпущен: ответ обязан прийти до release и не обратиться к нему.
	if elapsed > budget+1200*time.Millisecond {
		t.Fatalf("reload с ошибкой записи ждал %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload с ошибкой записи = %d, ждали 500: %s", w.Code, w.Body.String())
	}
	if got := stub.requests.Load(); got != 0 {
		t.Fatalf("холодный reload с ошибкой записи сходил в OpenBao %d раз, ждали 0", got)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("ошибка записи reload вызвала Resolve %d раз, ждали 0", got)
	}
	body := w.Body.String()
	if !strings.Contains(body, reloadHiddenDetails) {
		t.Fatalf("ответ без контролируемой причины при неполном инвентаре: %s", body)
	}
	for _, leak := range []string{secret, "disk full"} {
		if strings.Contains(body, leak) {
			t.Fatalf("сырой текст %q утёк в ответ: %s", leak, body)
		}
	}
	p6R8ConfigUnchanged(t, configPath, before, beforeErr)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ reload создал reload.request: %v", err)
	}
}

// R10 #3 (b): таймаут повторного чтения реестра в Runtime.Reload не резолвит
// секреты и не ходит в OpenBao даже при ${VAR} и холодном кэше.
func TestP6R10ReloadRuntimeRereadTimeoutNoOpenBao(t *testing.T) {
	requirePOSIX(t, "живой набор и SIGHUP")
	const varName = "P6_R10_REREAD_BAO_VAR"
	const budget = 350 * time.Millisecond
	stub := newP6R10BaoStub(t, "")
	e := newEnvCLI(t, realCLI(t))
	e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
	id := e.addSet(t, "live", "a")
	if err := e.m.sec.local.set(varName, "p6-r10-local-reread-value"); err != nil {
		t.Fatalf("env.json %s: %v", varName, err)
	}
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	e.m.sec.cacheDrop(varName)
	p6R10AttachBao(e.m.sec, stub.url)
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
	calls := p6R9CountSecrets(t)
	calls.Store(0)

	started := time.Now()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil) }()
	w := p6R8WaitReload(t, done, sw, budget+1200*time.Millisecond, "работающий reload завис на перечитывании снимка дольше reloadBudget")
	elapsed := time.Since(started)
	sw.release()
	sw.waitDone(t)

	if elapsed > budget+1200*time.Millisecond {
		t.Fatalf("работающий reload ждал Store.mu %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("работающий reload под Store.mu = %d, ждали ограниченный 500: %s", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	if !strings.Contains(body, "deadline") && !strings.Contains(body, "дедлайн") {
		t.Fatalf("ответ работающего reload без причины дедлайна: %s", w.Body.String())
	}
	if got := stub.requests.Load(); got != 0 {
		t.Fatalf("runtime reread timeout сходил в OpenBao %d раз, ждали 0", got)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("runtime reread timeout вызвал Resolve %d раз, ждали 0", got)
	}
	p6R8ConfigUnchanged(t, configPath, before, nil)
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("отказ работающего reload создал reload.request: %v", err)
	}
}

// R10 #3 (c): ack timeout при недоступном OpenBao остаётся ограниченным
// reloadBudget, не ходит в OpenBao и не вызывает Resolve. По контракту
// подтверждённый коммит без ack отвечает 200 reloaded:false с error, а не 500.
// Процесс набора — sleepCmd без обработчика SIGHUP: ack не приходит, а
// reload.status остаётся отсутствующим (чистый дедлайн) или нечитаемым (с диагностикой).
func TestP6R10ReloadAckTimeoutNoOpenBao(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	const varName = "P6_R10_ACK_BAO_VAR"
	const budget = 500 * time.Millisecond
	for _, tc := range []struct {
		name        string
		corruptStat bool
	}{
		{"missing-status-pure-timeout", false},
		{"unreadable-status-diagnostic", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := newP6R10BaoStub(t, "")
			e := newEnv(t, AuthOptions{Off: true})
			e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
			id := e.addSet(t, "noack", "a")
			set := e.m.store.Set(id)
			p6R10AttachBao(e.m.sec, stub.url)
			shortenReloadBudget(t, budget)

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
			if tc.corruptStat {
				obstructReloadStatus(t, ReloadStatusPath(e.dir, id))
			}
			calls := p6R9CountSecrets(t)
			calls.Store(0)

			started := time.Now()
			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
			elapsed := time.Since(started)
			if elapsed > budget+1500*time.Millisecond {
				t.Fatalf("ack timeout ждал %s при бюджете %s", elapsed, budget)
			}
			if w.Code != http.StatusOK {
				t.Fatalf("ack timeout = %d, ждали 200 committed reloaded:false по контракту: %s", w.Code, w.Body.String())
			}
			got := decode[struct {
				Reloaded bool   `json:"reloaded"`
				Error    string `json:"error"`
				Reason   string `json:"reason"`
			}](t, w)
			if got.Reloaded || !strings.Contains(got.Error, "применение перезагрузки не подтверждено") {
				t.Fatalf("ack timeout исход = %+v, ждали reloaded:false с неподтверждённой перезагрузкой", got)
			}
			if got := stub.requests.Load(); got != 0 {
				t.Fatalf("ack timeout сходил в OpenBao %d раз, ждали 0", got)
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("ack timeout вызвал Resolve %d раз, ждали 0", got)
			}
			if tc.corruptStat && !strings.Contains(w.Body.String(), reloadHiddenDetails) {
				t.Fatalf("диагностика ack timeout при неполном инвентаре не скрыта: %s", w.Body.String())
			}
		})
	}
}

// R10 #3 (d): успешный reload остановленного и работающего набора с ${VAR} и
// холодным кэшем не вызывает Resolve и не обращается к OpenBao.
func TestP6R10ReloadSuccessNoOpenBaoColdCache(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		const varName = "P6_R10_STOPPED_BAO_VAR"
		stub := newP6R10BaoStub(t, "")
		t.Setenv("BAO_ADDR", stub.url)
		t.Setenv("BAO_TOKEN", "p6r10tok")
		e := newEnv(t, AuthOptions{Off: true})
		e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
		id := e.addSet(t, "reload", "a")
		calls := p6R9CountSecrets(t)
		calls.Store(0)

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
		status(t, w, http.StatusOK)
		if !strings.Contains(w.Body.String(), `"reloaded":false`) {
			t.Fatalf("ответ остановленного reload без reloaded=false: %s", w.Body.String())
		}
		if got := stub.requests.Load(); got != 0 {
			t.Fatalf("успешный остановленный reload сходил в OpenBao %d раз, ждали 0", got)
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("успешный остановленный reload вызвал Resolve %d раз, ждали 0", got)
		}
	})
	t.Run("running", func(t *testing.T) {
		requirePOSIX(t, "живой набор и SIGHUP")
		const varName = "P6_R10_RUNNING_BAO_VAR"
		stub := newP6R10BaoStub(t, "")
		e := newEnvCLI(t, realCLI(t))
		e.addServerWithEnv(t, "a", map[string]string{"K": "${" + varName + "}"})
		id := e.addSet(t, "live", "a")
		if err := e.m.sec.local.set(varName, "p6-r10-local-running-value"); err != nil {
			t.Fatalf("env.json %s: %v", varName, err)
		}
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		e.m.sec.cacheDrop(varName)
		p6R10AttachBao(e.m.sec, stub.url)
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
		if got := stub.requests.Load(); got != 0 {
			t.Fatalf("успешный работающий reload сходил в OpenBao %d раз, ждали 0", got)
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("успешный работающий reload вызвал Resolve %d раз, ждали 0", got)
		}
	})
}

// R10 #4 (a): запоздалый POST старого экземпляра, задержанный между чтением
// Instance и публикацией pending, не затирает pending нового набора: проверка
// актуального экземпляра и публикация идут под per-set замком.
func TestP6R10OAuthDelayedPublishDoesNotOverwriteNewPending(t *testing.T) {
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

	oldPublishEntered := make(chan struct{})
	oldPublishRelease := make(chan struct{})
	var publishOnce sync.Once
	releasePublish := func() { publishOnce.Do(func() { close(oldPublishRelease) }) }
	t.Cleanup(releasePublish)
	prevHook := authorizeBeforePublishHook
	authorizeBeforePublishHook = func(setID string, instance uint64) {
		if setID == id && instance == oldInstance {
			close(oldPublishEntered)
			<-oldPublishRelease
		}
	}
	t.Cleanup(func() { authorizeBeforePublishHook = prevHook })

	newConnectEntered := make(chan struct{})
	newConnectRelease := make(chan struct{})
	var connectOnce sync.Once
	releaseConnect := func() { connectOnce.Do(func() { close(newConnectRelease) }) }
	t.Cleanup(releaseConnect)
	var connects atomic.Int32
	prevConnect := authorizeConnect
	authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
		if connects.Add(1) == 1 {
			close(newConnectEntered)
			<-newConnectRelease
		}
		return nil, errors.New("new login failed")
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

	oldDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		oldDone <- e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/remote/authorize", nil)
	}()
	select {
	case <-oldPublishEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("старый POST не дошёл до барьера перед публикацией за 5 с")
	}

	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	if newID := e.addSet(t, "oauthset", "remote"); newID != id {
		t.Fatalf("пересозданный набор получил id %q, ждали %q", newID, id)
	}
	newSet := e.m.store.Set(id)
	if newSet == nil || newSet.Instance == oldInstance {
		t.Fatalf("новый набор не сменил Instance: old=%d new=%+v", oldInstance, newSet)
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/remote/authorize", nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST authorize нового входа: код %d, ждали 202: %s", w.Code, w.Body.String())
	}
	select {
	case <-newConnectEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("новый вход не дошёл до authorizeConnect за 5 с")
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	if got := decode[authFlow](t, w); got.State != "pending" {
		t.Fatalf("статус нового набора до завершения старого POST = %+v, ждали pending", got)
	}

	releasePublish()
	select {
	case wOld := <-oldDone:
		if wOld.Code != http.StatusNotFound {
			t.Fatalf("запоздалый POST старого экземпляра = %d, ждали 404 без публикации: %s", wOld.Code, wOld.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("запоздалый POST старого экземпляра не завершился после release")
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/servers/remote/authorize/status", nil)
	status(t, w, http.StatusOK)
	if got := decode[authFlow](t, w); got.State != "pending" {
		t.Fatalf("старый POST перезаписал pending нового набора: %+v, ждали pending", got)
	}

	releaseConnect()
	select {
	case gotInstance := <-done:
		if gotInstance != newSet.Instance {
			t.Fatalf("завершился вход экземпляра %d, ждали новый %d", gotInstance, newSet.Instance)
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

// R10 #4 (b): барьер ПОСЛЕ успешной проверки Instance и ВНУТРИ открытия
// oauth.Store: DELETE того же набора обязан ждать per-set замок, пока идёт
// OpenStore, а после DELETE устаревший вход ничего не пишет и каталог исчезает.
func TestP6R10OAuthOpenStoreBlocksDeleteUnderSetLock(t *testing.T) {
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

	setDir := filepath.Join(e.dir, "sets", id)
	openEntered := make(chan struct{})
	openRelease := make(chan struct{})
	var openOnce sync.Once
	releaseOpen := func() { openOnce.Do(func() { close(openRelease) }) }
	t.Cleanup(releaseOpen)
	prevOpen := openOAuthStore
	openOAuthStore = func(dir string) (*oauth.Store, error) {
		if dir == setDir {
			close(openEntered)
			<-openRelease
		}
		return prevOpen(dir)
	}
	t.Cleanup(func() { openOAuthStore = prevOpen })

	connectEntered := make(chan struct{})
	connectRelease := make(chan struct{})
	var connectOnce sync.Once
	releaseConnect := func() { connectOnce.Do(func() { close(connectRelease) }) }
	t.Cleanup(releaseConnect)
	saveResult := make(chan error, 1)
	clientResult := make(chan error, 1)
	prevConnect := authorizeConnect
	authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
		close(connectEntered)
		<-connectRelease
		key := oauth.Key(srv.Name, srv.URL)
		saveErr := conn.Store.Save(key, &oauth2.Token{AccessToken: "old-token", TokenType: "Bearer"})
		saveResult <- saveErr
		clientResult <- conn.Store.SaveClient(key, oauth.ClientInfo{ClientID: "old-client", TokenURL: "http://127.0.0.1:1/token"})
		return nil, errors.New("stale login finished")
	}
	t.Cleanup(func() { authorizeConnect = prevConnect })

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
	case <-openEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("вход не дошёл до OpenStore после проверки Instance за 5 с")
	}

	deleteDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { deleteDone <- e.do(t, http.MethodDelete, "/api/sets/"+id, nil) }()
	select {
	case wDel := <-deleteDone:
		releaseOpen()
		releaseConnect()
		t.Fatalf("DELETE прошёл во время OpenStore, не дождавшись per-set замка: %d %s", wDel.Code, wDel.Body.String())
	case <-time.After(200 * time.Millisecond):
	}
	// DELETE всё ещё ждёт per-set замок: отпускаем OpenStore.
	releaseOpen()
	select {
	case wDel := <-deleteDone:
		status(t, wDel, http.StatusOK)
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE не завершился после release OpenStore за 5 с")
	}
	if _, err := os.Stat(setDir); !os.IsNotExist(err) {
		t.Fatalf("после DELETE каталог sets/%s остался: %v", id, err)
	}

	select {
	case <-connectEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("устаревший вход не дошёл до authorizeConnect после OpenStore")
	}
	releaseConnect()
	select {
	case err := <-saveResult:
		if !errors.Is(err, errOAuthStaleInstance) {
			t.Fatalf("Save старого входа после DELETE = %v, ждали errOAuthStaleInstance", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("старый вход не сообщил результат Save")
	}
	select {
	case err := <-clientResult:
		if !errors.Is(err, errOAuthStaleInstance) {
			t.Fatalf("SaveClient старого входа после DELETE = %v, ждали errOAuthStaleInstance", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("старый вход не сообщил результат SaveClient")
	}
	select {
	case gotInstance := <-done:
		if gotInstance != oldInstance {
			t.Fatalf("завершился вход экземпляра %d, ждали старый %d", gotInstance, oldInstance)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("старый вход не завершился после release за 5 с")
	}
	if _, err := os.Stat(setDir); !os.IsNotExist(err) {
		t.Fatalf("старый вход пересоздал каталог sets/%s после DELETE: %v", id, err)
	}
	for _, name := range []string{"oauth.json", "oauth-clients.json"} {
		if _, err := os.Stat(filepath.Join(setDir, name)); !os.IsNotExist(err) {
			t.Fatalf("старый вход записал %s после DELETE: %v", name, err)
		}
	}
}
