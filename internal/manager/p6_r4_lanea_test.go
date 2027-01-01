package manager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

func shortenLockWaitCeiling(t *testing.T, d time.Duration) {
	t.Helper()
	old := lockWaitCeiling
	lockWaitCeiling = d
	t.Cleanup(func() { lockWaitCeiling = old })
}

// p6RequireCodeNoBody и p6DecodeCreated не печатают тело ответа: ответ на
// создание набора и выдачу ключа содержит одноразовый bearer-токен.
func p6RequireCodeNoBody(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("код = %d, ожидался %d (тело скрыто: может содержать ключ)", w.Code, want)
	}
}

func p6DecodeCreated(t *testing.T, w *httptest.ResponseRecorder) (id, token string) {
	t.Helper()
	var v struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("ответ создания (код %d) не разобран как JSON", w.Code)
	}
	return v.ID, v.Token
}

func obstructReloadStatus(t *testing.T, statusPath string) {
	t.Helper()
	if _, err := os.Stat(statusPath); err == nil {
		if err := os.Rename(statusPath, statusPath+".prev"); err != nil {
			t.Fatalf("перенос reload.status: %v", err)
		}
	}
	if err := os.MkdirAll(statusPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusPath, "block"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func p6ServeHTTP(e *env, method, path, body string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	return w
}

// A5: после успешной замены servers.json ошибка записи reload.request — это
// committed_not_applied исход (RestartNeeded/Error), а не ошибка «ничего не
// записали».
func TestP6R4ReloadPostCommitRequestFailureOutcome(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	oldHook := reloadPhaseHook
	t.Cleanup(func() { reloadPhaseHook = oldHook })

	dir := t.TempDir()
	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "postcommit", Port: 19991, Token: "k"}
	rt.mu.Lock()
	rt.procs[set.ID] = &process{pid: 4242, port: set.Port, done: make(chan struct{})}
	rt.mu.Unlock()

	reloadPhaseHook = func(phase, id string) {
		if phase == reloadPhaseAfterCommit {
			if err := os.MkdirAll(ReloadRequestPath(dir, id), 0o700); err != nil {
				t.Fatalf("подготовка reload.request: %v", err)
			}
		}
	}
	out, err := rt.Reload(context.Background(), set, nil)
	if err != nil {
		t.Fatalf("ошибка после коммита вернулась как error: %v", err)
	}
	if len(out.RestartNeeded) != 1 || out.RestartNeeded[0] != "process" {
		t.Fatalf("restartNeeded = %v, ждали [process]", out.RestartNeeded)
	}
	if !strings.Contains(out.Error, "конфигурация набора записана, но перезагрузка не применена") ||
		!strings.Contains(out.Error, "не удалось записать запрос перезагрузки") {
		t.Fatalf("out.Error = %q, ждали committed_not_applied с причиной reload.request", out.Error)
	}
	if _, err := os.Stat(filepath.Join(dir, "sets", set.ID, "servers.json")); err != nil {
		t.Fatalf("servers.json не записан: %v", err)
	}
}

// A5: API отдаёт тот же committed_not_applied исход 200 с restartNeeded, а не
// 500 «конфигурация не записана».
func TestP6R4ReloadAPIMapsPostCommitRequestFailure(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	oldHook := reloadPhaseHook
	t.Cleanup(func() { reloadPhaseHook = oldHook })

	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "api", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	reloadPhaseHook = func(phase, setID string) {
		if phase == reloadPhaseAfterCommit {
			if err := os.MkdirAll(ReloadRequestPath(e.dir, setID), 0o700); err != nil {
				t.Fatalf("подготовка reload.request: %v", err)
			}
		}
	}
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded      bool     `json:"reloaded"`
		RestartNeeded []string `json:"restartNeeded"`
		Error         string   `json:"error"`
		Reason        string   `json:"reason"`
	}](t, w)
	if got.Reloaded {
		t.Fatalf("reloaded=true при незаписанном reload.request: %s", w.Body.String())
	}
	if len(got.RestartNeeded) != 1 || got.RestartNeeded[0] != "process" {
		t.Fatalf("restartNeeded = %v, ждали [process]", got.RestartNeeded)
	}
	if !strings.Contains(got.Error, "конфигурация набора записана, но перезагрузка не применена") ||
		!strings.Contains(got.Error, "не удалось записать запрос перезагрузки") || got.Reason == "" {
		t.Fatalf("API исход = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json")); err != nil {
		t.Fatalf("servers.json не записан: %v", err)
	}
}

// A5: SIGHUP отправлен, ack не пришёл — текст отличает неподтверждённое
// применение от подтверждённого отказа процесса.
func TestP6R4ReloadAPIUnconfirmedAckWording(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	shortenReloadBudget(t, 150*time.Millisecond)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "noack", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	statusPath := ReloadStatusPath(e.dir, id)
	obstructReloadStatus(t, statusPath)
	started := time.Now()
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	elapsed := time.Since(started)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded bool   `json:"reloaded"`
		Error    string `json:"error"`
		Reason   string `json:"reason"`
	}](t, w)
	if got.Reloaded {
		t.Fatalf("reloaded=true без ack: %s", w.Body.String())
	}
	if !strings.Contains(got.Error, "применение перезагрузки не подтверждено") ||
		!strings.Contains(got.Error, "не подтвердил перезагрузку") {
		t.Fatalf("error = %q, ждали неподтверждённое применение", got.Error)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("reload без ack ждал %s, ожидался bounded reloadBudget", elapsed)
	}
}

// A4: автостарт без явного дедлайна запроса ограничен локальным потолком
// ожидания внешнего замка и не висит, пока чужой процесс держит toollock.
func TestP6R4AutoStartBoundedUnderHeldToolLock(t *testing.T) {
	shortenLockWaitCeiling(t, 120*time.Millisecond)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")

	oldRemove := removeSetDir
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan struct{})
	var releaseOnce sync.Once
	releaseLock := func() {
		releaseOnce.Do(func() {
			close(release)
			<-holderDone
		})
	}
	defer releaseLock()
	removeSetDir = func(path string) error {
		err := oldRemove(path)
		if err == nil && filepath.Base(path) == "auto" {
			// Чистка нового каталога уже прошла; держим внешний toollock
			// ровно к тому моменту, когда начнётся старт набора.
			go func() {
				defer close(holderDone)
				_ = toollock.UpdateContext(context.Background(), toollock.Path(e.dir, "auto"), func(*toollock.File) bool {
					close(held)
					<-release
					return false
				})
			}()
			<-held
		}
		return err
	}
	t.Cleanup(func() { removeSetDir = oldRemove })

	done := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() {
		done <- p6ServeHTTP(e, http.MethodPost, "/api/sets", `{"name":"auto","servers":["a"],"autostart":true}`)
	}()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(5 * time.Second):
		releaseLock()
		<-done
		t.Fatal("автостарт набора завис на внешнем замке toollock")
	}
	elapsed := time.Since(started)
	releaseLock()
	p6RequireCodeNoBody(t, w, http.StatusCreated)
	created := decode[struct {
		ID      string `json:"id"`
		Runtime struct {
			Running bool `json:"running"`
		} `json:"runtime"`
	}](t, w)
	if created.ID != "auto" || !created.Runtime.Running {
		t.Fatalf("автостарт не поднял набор: %+v", created)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("автостарт шёл %s при потолке замка 120ms", elapsed)
	}
}

// A4: startSet с context.Background (без дедлайна вызывающего) тоже не висит
// на внешнем toollock: pruneLock ограничивает ожидание сам.
func TestP6R4StartSetBackgroundContextBoundedUnderHeldToolLock(t *testing.T) {
	shortenLockWaitCeiling(t, 120*time.Millisecond)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "bg", "a")
	set := e.m.store.Set(id)
	if set == nil {
		t.Fatal("набор не создан")
	}
	release := holdToolLock(t, toollock.Path(e.dir, id))
	released := false
	defer func() {
		if !released {
			release()
		}
	}()

	type result struct {
		status RuntimeStatus
		err    error
	}
	done := make(chan result, 1)
	started := time.Now()
	go func() {
		st, err := e.m.startSet(context.Background(), set)
		done <- result{st, err}
	}()
	var got result
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		release()
		released = true
		<-done
		t.Fatal("startSet(context.Background()) завис на внешнем замке toollock")
	}
	elapsed := time.Since(started)
	release()
	released = true
	if got.err != nil {
		t.Fatalf("startSet: %v", got.err)
	}
	if !got.status.Running {
		t.Fatalf("набор не запущен: %+v", got.status)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("startSet шёл %s при потолке замка 120ms", elapsed)
	}
}

func activeKeyTokens(t *testing.T, set *registry.Set, revokedID string) (remaining, revoked string) {
	t.Helper()
	for _, k := range set.Keys {
		if k.RevokedAt != "" || k.Token == "" {
			continue
		}
		if k.ID == revokedID {
			revoked = k.Token
			continue
		}
		if remaining == "" {
			remaining = k.Token
		}
	}
	if remaining == "" || revoked == "" {
		t.Fatalf("не нашли два активных ключа: remaining=%v revoked=%v", remaining != "", revoked != "")
	}
	return remaining, revoked
}

func issueExtraKey(t *testing.T, e *env, id string) string {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", map[string]any{"label": "ci"})
	p6RequireCodeNoBody(t, w, http.StatusOK)
	var v struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Key.ID == "" {
		t.Fatalf("ответ выдачи ключа (код %d) не разобран", w.Code)
	}
	return v.Key.ID
}

func serverJSONHas(t *testing.T, e *env, id, token string) bool {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(e.dir, "sets", id, "servers.json"))
	if err != nil {
		t.Fatalf("servers.json не прочитан: %v", err)
	}
	return strings.Contains(string(body), token)
}

// A4: отзыв одного из двух ключей при занятом внешнем toollock завершается
// за ограниченное время, применяет список без отозванного ключа, а второй
// ключ остаётся действующим; набор не висит на замке.
func TestP6R4KeyRevokeBoundedUnderHeldToolLockAndApplies(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	shortenLockWaitCeiling(t, 120*time.Millisecond)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "revoke", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	secondID := issueExtraKey(t, e, id)
	remaining, revoked := activeKeyTokens(t, e.m.store.Set(id), secondID)

	release := holdToolLock(t, toollock.Path(e.dir, id))
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	done := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() {
		done <- p6ServeHTTP(e, http.MethodDelete, "/api/sets/"+id+"/keys/"+secondID, "")
	}()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(5 * time.Second):
		release()
		released = true
		<-done
		t.Fatal("отзыв ключа завис на внешнем замке toollock")
	}
	elapsed := time.Since(started)
	release()
	released = true
	status(t, w, http.StatusOK)
	got := decode[struct {
		Stopped    bool `json:"stopped"`
		ActiveKeys int  `json:"activeKeys"`
	}](t, w)
	if got.Stopped || got.ActiveKeys != 1 {
		t.Fatalf("отзыв одного из двух ключей при занятом замке: stopped=%v activeKeys=%d", got.Stopped, got.ActiveKeys)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("отзыв шёл %s при потолке замка 120ms", elapsed)
	}
	if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
		t.Fatal("servers.json не содержит новый список ключей без отозванного")
	}
	if set := e.m.store.Set(id); set == nil || !e.m.rt.status(set).Running {
		t.Fatal("набор не работает после применения списка ключей")
	}
}

// A4: если живой набор не подтвердил новый список ключей (reload не дошёл),
// отозванный ключ не должен остаться действующим — набор гасится, а оставшийся
// ключ поднимает его снова.
func TestP6R4KeyRevokeStopsSetWhenReloadUnconfirmed(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	shortenReloadBudget(t, 150*time.Millisecond)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "revoke-stop", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	secondID := issueExtraKey(t, e, id)
	remaining, revoked := activeKeyTokens(t, e.m.store.Set(id), secondID)

	statusPath := ReloadStatusPath(e.dir, id)
	obstructReloadStatus(t, statusPath)
	done := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() {
		done <- p6ServeHTTP(e, http.MethodDelete, "/api/sets/"+id+"/keys/"+secondID, "")
	}()
	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("отзыв ключа завис при неподтверждённом reload")
	}
	elapsed := time.Since(started)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Stopped     bool   `json:"stopped"`
		ActiveKeys  int    `json:"activeKeys"`
		ReloadError string `json:"reloadError"`
	}](t, w)
	if !got.Stopped || got.ActiveKeys != 1 || got.ReloadError == "" {
		t.Fatalf("отзыв при неподтверждённом reload: stopped=%v activeKeys=%d reloadError=%v", got.Stopped, got.ActiveKeys, got.ReloadError != "")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("отзыв с неподтверждённым reload шёл %s", elapsed)
	}
	set := e.m.store.Set(id)
	if set == nil {
		t.Fatal("набор исчез из реестра при отзыве ключа")
	}
	if e.m.rt.status(set).Running || set.LastState != "stopped" {
		t.Fatalf("набор не остановлен после неотданного списка ключей: running=%v lastState=%q", e.m.rt.status(set).Running, set.LastState)
	}
	if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
		t.Fatal("servers.json на диске не содержит оставшийся ключ без отозванного")
	}
	if err := os.Rename(statusPath, statusPath+".moved"); err != nil {
		t.Fatalf("освобождение reload.status: %v", err)
	}
	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	if st := decode[RuntimeStatus](t, w); !st.Running {
		t.Fatalf("набор с оставшимся ключом не поднялся: %+v", st)
	}
	if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
		t.Fatal("после перезапуска действует не тот список ключей")
	}
}

// A7: запоздалый reload старого экземпляра после DELETE→CREATE того же id
// возвращает 404 и не трогает новый набор (ни конфиг, ни процесс).
func TestP6R4OldReloadAfterRecreateDoesNotTouchNewSet(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reuse", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	oldSet := e.m.store.Set(id)
	if oldSet == nil {
		t.Fatal("старый набор не создан")
	}
	oldInstance, oldToken := oldSet.Instance, oldSet.Token

	entered := make(chan struct{})
	release := make(chan struct{})
	oldHook := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(hookID string) {
		if hookID == id {
			close(entered)
			<-release
		}
	}
	t.Cleanup(func() { setReloadBeforeLockHook = oldHook })
	reloadDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reloadDone <- p6ServeHTTP(e, http.MethodPost, "/api/sets/"+id+"/reload", "")
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("старый reload не дошёл до шва перед замком")
	}
	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	createResp := p6ServeHTTP(e, http.MethodPost, "/api/sets", `{"name":"reuse","servers":["a"],"autostart":true}`)
	p6RequireCodeNoBody(t, createResp, http.StatusCreated)
	createdID, createdToken := p6DecodeCreated(t, createResp)
	if createdID != id || createdToken == "" || createdToken == oldToken {
		t.Fatal("новый набор не получил свой id/ключ")
	}
	newSet := e.m.store.Set(id)
	if newSet == nil || newSet.Instance == oldInstance || newSet.Token != createdToken {
		t.Fatal("новый набор не стал отдельным экземпляром")
	}
	newStatus := e.m.rt.status(newSet)
	if !newStatus.Running || newStatus.Port == 0 {
		t.Fatalf("новый набор не запущен: %+v", newStatus)
	}

	close(release)
	var reloadResp *httptest.ResponseRecorder
	select {
	case reloadResp = <-reloadDone:
	case <-time.After(5 * time.Second):
		t.Fatal("старый reload завис после release")
	}
	if reloadResp.Code != http.StatusNotFound {
		t.Fatalf("старый reload получил %d, ожидался 404: %s", reloadResp.Code, reloadResp.Body.String())
	}
	after := e.m.store.Set(id)
	if after == nil || after.Instance != newSet.Instance || after.Token != createdToken {
		t.Fatal("старый reload изменил запись нового набора")
	}
	if e.m.rt.proc(id) == nil || !e.m.rt.status(after).Running {
		t.Fatal("старый reload остановил процесс нового набора")
	}
	if got := getApplied(t, newStatus.Port); got.Generation != 0 {
		t.Fatalf("старый reload перезагрузил новый набор: generation=%d", got.Generation)
	}
	if !serverJSONHas(t, e, id, createdToken) || serverJSONHas(t, e, id, oldToken) {
		t.Fatal("старый reload подменил servers.json нового набора")
	}
}

// A7: сам Runtime.Reload под замком отвергает снимок старого экземпляра,
// даже если между снимком handler-а и захватом замка id успели пересоздать:
// 404 и ни servers.json, ни reload.request не появляются.
func TestP6R4RuntimeReloadRejectsRecreatedInstance(t *testing.T) {
	dir := t.TempDir()
	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	oldSet := &registry.Set{ID: "same", Instance: 1, Port: 19991, Token: "old"}
	newSet := &registry.Set{ID: "same", Instance: 2, Port: 19991, Token: "new"}
	rt.mu.Lock()
	rt.procs[oldSet.ID] = &process{pid: 4242, port: oldSet.Port, done: make(chan struct{})}
	rt.mu.Unlock()
	rt.reload = func(id string) (*registry.Set, []registry.Server) {
		if id == oldSet.ID {
			return newSet, nil
		}
		return nil, nil
	}
	_, err := rt.Reload(context.Background(), oldSet, nil)
	var he *httpError
	if !errors.As(err, &he) || he.status != http.StatusNotFound {
		t.Fatalf("Reload старого экземпляра: err=%v, ждали 404", err)
	}
	for _, path := range []string{
		filepath.Join(dir, "sets", oldSet.ID, "servers.json"),
		ReloadRequestPath(dir, oldSet.ID),
	} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("Reload старого экземпляра создал %s: %v", filepath.Base(path), statErr)
		}
	}
}

// A7: запоздалый STOP старого экземпляра после DELETE→CREATE того же id
// возвращает 404 и не гасит новый набор.
func TestP6R4OldStopAfterRecreateDoesNotStopNewSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "reuse-stop", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	oldSet := e.m.store.Set(id)
	if oldSet == nil {
		t.Fatal("старый набор не создан")
	}
	oldInstance, oldToken := oldSet.Instance, oldSet.Token

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	oldHook := stopBeforeLockHook
	stopBeforeLockHook = func(hookID string) {
		if hookID == id {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
	}
	t.Cleanup(func() { stopBeforeLockHook = oldHook })
	stopDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		stopDone <- p6ServeHTTP(e, http.MethodPost, "/api/sets/"+id+"/stop", "")
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("старый STOP не дошёл до шва перед замком")
	}
	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	createResp := p6ServeHTTP(e, http.MethodPost, "/api/sets", `{"name":"reuse-stop","servers":["a"],"autostart":true}`)
	p6RequireCodeNoBody(t, createResp, http.StatusCreated)
	createdID, createdToken := p6DecodeCreated(t, createResp)
	if createdID != id {
		t.Fatalf("новый набор получил id %q", createdID)
	}
	newSet := e.m.store.Set(id)
	if newSet == nil || newSet.Instance == oldInstance || newSet.Token == oldToken || newSet.Token != createdToken || createdToken == "" {
		t.Fatal("новый набор не отдельный экземпляр")
	}
	if !e.m.rt.status(newSet).Running {
		t.Fatal("новый набор не запущен до запоздалого STOP")
	}

	close(release)
	var stopResp *httptest.ResponseRecorder
	select {
	case stopResp = <-stopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("старый STOP завис после release")
	}
	if stopResp.Code != http.StatusNotFound {
		t.Fatalf("старый STOP получил %d, ожидался 404: %s", stopResp.Code, stopResp.Body.String())
	}
	after := e.m.store.Set(id)
	if after == nil || after.Instance != newSet.Instance || after.Token != newSet.Token {
		t.Fatal("старый STOP изменил запись нового набора")
	}
	if !e.m.rt.status(after).Running || after.LastState != "running" {
		t.Fatalf("старый STOP погасил новый набор: running=%v lastState=%q", e.m.rt.status(after).Running, after.LastState)
	}
	if e.m.rt.proc(id) == nil {
		t.Fatal("старый STOP снял процесс нового набора")
	}
}

// A7/paladin: частичное удаление оставило oauth.json старого экземпляра.
// Пока остатки не очищены, CREATE того же id отклоняется; после очистки новый
// набор получает чистый каталог без старого OAuth.
func TestP6R4PartialDeleteOAuthNotInheritedByRecreate(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "oauthset", "a")
	oldSet := e.m.store.Set(id)
	if oldSet == nil {
		t.Fatal("старый набор не создан")
	}
	oldToken := oldSet.Token
	dir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oauthPath := filepath.Join(dir, "oauth.json")
	if err := os.WriteFile(oauthPath, []byte(`{"token":"stale"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRemove := removeSetDir
	failRemove := true
	removeSetDir = func(path string) error {
		if failRemove && filepath.Base(path) == id {
			return os.ErrPermission
		}
		return oldRemove(path)
	}
	t.Cleanup(func() { removeSetDir = oldRemove })

	w := e.do(t, http.MethodDelete, "/api/sets/"+id, nil)
	status(t, w, http.StatusInternalServerError)
	got := decode[struct {
		Partial bool `json:"partial"`
	}](t, w)
	if !got.Partial {
		t.Fatalf("DELETE не отметил partial: %s", w.Body.String())
	}
	if e.m.store.Set(id) != nil {
		t.Fatal("строка старого набора осталась в реестре")
	}
	if _, err := os.Stat(oauthPath); err != nil {
		t.Fatalf("oauth.json старого набора не остался для проверки: %v", err)
	}

	// Пока очистка не удалась, CREATE того же id отклоняется и не публикует
	// запись, которая унаследовала бы старый каталог.
	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "oauthset", "servers": []string{"a"}})
	p6RequireCodeNoBody(t, w, http.StatusConflict)
	if e.m.store.Set(id) != nil {
		t.Fatal("CREATE опубликовал набор поверх неочищенного старого каталога")
	}
	if _, err := os.Stat(oauthPath); err != nil {
		t.Fatalf("oauth.json старого набора исчез при отклонённом CREATE: %v", err)
	}

	failRemove = false
	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "oauthset", "servers": []string{"a"}})
	p6RequireCodeNoBody(t, w, http.StatusCreated)
	createdID, createdToken := p6DecodeCreated(t, w)
	if createdID != id || createdToken == "" || createdToken == oldToken {
		t.Fatal("новый набор не получил свежий ключ")
	}
	if _, err := os.Stat(oauthPath); !os.IsNotExist(err) {
		t.Fatalf("новый набор унаследовал oauth.json старого: %v", err)
	}
}
