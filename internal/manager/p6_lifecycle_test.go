package manager

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// DELETE старого набора и CREATE нового с тем же id не должны переплетаться:
// создание ждёт замок набора, пока удаление не очистит каталог, поэтому
// запоздалая очистка старого id не удаляет каталог и процесс нового набора.
func TestP6DeleteRecreateSameIDKeepsNewSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "same", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	oldSet := e.m.store.Set(id)
	if oldSet == nil || oldSet.Instance == 0 {
		t.Fatalf("старый набор без instance: %+v", oldSet)
	}
	oldInstance, oldToken := oldSet.Instance, oldSet.Token

	cleanupEntered := make(chan struct{})
	releaseCleanup := make(chan struct{})
	var releaseCleanupOnce sync.Once
	releaseCleanupFn := func() { releaseCleanupOnce.Do(func() { close(releaseCleanup) }) }
	defer releaseCleanupFn()
	var removeCalls int
	oldRemove := removeSetDir
	removeSetDir = func(path string) error {
		removeCalls++
		if removeCalls == 1 {
			close(cleanupEntered)
			<-releaseCleanup
		}
		return oldRemove(path)
	}
	t.Cleanup(func() { removeSetDir = oldRemove })

	createEntered := make(chan struct{})
	releaseCreate := make(chan struct{})
	var releaseCreateOnce sync.Once
	releaseCreateFn := func() { releaseCreateOnce.Do(func() { close(releaseCreate) }) }
	defer releaseCreateFn()
	oldCreateHook := setCreateBeforeLockHook
	setCreateBeforeLockHook = func(name string) {
		if name == id {
			close(createEntered)
			<-releaseCreate
		}
	}
	t.Cleanup(func() { setCreateBeforeLockHook = oldCreateHook })

	serve := func(method, path, body string) *httptest.ResponseRecorder {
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
	deleteDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		deleteDone <- serve(http.MethodDelete, "/api/sets/"+id, "")
	}()
	select {
	case <-cleanupEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE не дошёл до очистки каталога")
	}

	createDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		createDone <- serve(http.MethodPost, "/api/sets", `{"name":"same","servers":["a"],"autostart":true}`)
	}()
	select {
	case <-createEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("CREATE не дошёл до шва перед замком")
	}
	// Создание отпущено к замку, но удаление ещё держит его в очистке:
	// исправный CREATE обязан ждать, а не публиковать запись реестра.
	releaseCreateFn()
	var createEarly *httptest.ResponseRecorder
	blocked := true
	select {
	case createEarly = <-createDone:
		blocked = false
	case <-time.After(120 * time.Millisecond):
	}
	releaseCleanupFn()
	deleteResp := <-deleteDone
	createResp := createEarly
	if createResp == nil {
		createResp = <-createDone
	}
	if !blocked {
		t.Fatalf("CREATE завершился, пока DELETE держал замок набора в очистке: код %d", createEarly.Code)
	}
	status(t, deleteResp, http.StatusOK)
	p6RequireCodeNoBody(t, createResp, http.StatusCreated)

	createdID, createdToken := p6DecodeCreated(t, createResp)
	if createdID != id {
		t.Fatalf("новый набор получил id %q, ожидался тот же %q", createdID, id)
	}
	newSet := e.m.store.Set(id)
	if newSet == nil {
		t.Fatal("новый набор с тем же id исчез из реестра")
	}
	if newSet.Instance == oldInstance {
		t.Fatalf("новый набор унаследовал instance старого: %d", newSet.Instance)
	}
	if newSet.Token == "" || createdToken == "" || newSet.Token != createdToken || newSet.Token == oldToken {
		t.Fatal("ключ нового набора не совпал с выданным при создании или совпал со старым")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json")); err != nil {
		t.Fatalf("каталог нового набора удалён запоздалым DELETE: %v", err)
	}
	if e.m.rt.proc(id) == nil || !e.m.rt.status(newSet).Running {
		t.Fatalf("процесс нового набора не живёт: proc=%v status=%+v", e.m.rt.proc(id) != nil, e.m.rt.status(newSet))
	}
	var createdView struct {
		Runtime struct {
			Running bool `json:"running"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(createResp.Body.Bytes(), &createdView); err != nil || !createdView.Runtime.Running {
		t.Fatal("ответ CREATE не показывает работающий набор")
	}
}

// Forget не отбирает mutex набора у тех, кто уже получил его из карты или
// ждёт: иначе один id получает два разных замка одновременно.
func TestP6ForgetKeepsSetLockWhileReferenced(t *testing.T) {
	rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, nil)
	l1 := rt.SetLock("same")
	rt.Forget("same", rt.procGen("same"))
	l2 := rt.SetLock("same")
	if l1 != l2 {
		t.Fatal("Forget удалил mutex из карты, пока на него есть ссылка")
	}
	l1.Lock()
	if l2.mu.TryLock() {
		l2.Unlock()
		l1.Unlock()
		t.Fatal("l2.TryLock прошёл, пока l1 удерживает тот же mutex")
	}
	l1.Unlock()
	l2.Lock()
	if l1.mu.TryLock() {
		l1.Unlock()
		l2.Unlock()
		t.Fatal("l1.TryLock прошёл, пока l2 удерживает тот же mutex")
	}
	l2.Unlock()
}

// Forget старого поколения не должен снимать процесс и кольцо нового
// поколения того же id.
func TestP6ForgetOnlyCurrentGeneration(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "gen", "a")
	set := e.m.store.Set(id)
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	gen1 := e.m.rt.procGen(id)
	if gen1 == 0 {
		t.Fatal("поколение процесса не назначено")
	}

	e.m.rt.Stop(set)
	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	gen2 := e.m.rt.procGen(id)
	if gen2 <= gen1 {
		t.Fatalf("поколение не выросло: %d → %d", gen1, gen2)
	}

	e.m.rt.Forget(id, gen1)
	if e.m.rt.proc(id) == nil || !e.m.rt.status(set).Running {
		t.Fatal("Forget старого поколения снял процесс нового набора с тем же id")
	}
	e.m.rt.Stop(set)
}

// Reload остановленного набора, удалённого в окне между снимком и замком,
// обязан вернуть 404 и не воссоздать каталог sets/<id>.
func TestP6ReloadStoppedAfterDeleteDoesNotRecreateDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "gone")
	setDir := filepath.Join(e.dir, "sets", id)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldHook := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(string) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	t.Cleanup(func() { setReloadBeforeLockHook = oldHook })

	reloadDone := make(chan int, 1)
	go func() {
		reloadDone <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil).Code
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("reload не дошёл до шва перед замком")
	}
	w := e.do(t, http.MethodDelete, "/api/sets/"+id, nil)
	status(t, w, http.StatusOK)
	close(release)

	select {
	case code := <-reloadDone:
		if code != http.StatusNotFound {
			t.Fatalf("reload удалённого набора вернул %d, ожидался 404", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reload завис")
	}
	if _, err := os.Stat(setDir); !os.IsNotExist(err) {
		t.Fatalf("reload воссоздал каталог удалённого набора: %v", err)
	}
}

// STOP, пишущий lastState=stopped, не должен затирать running, записанный
// уже поднявшимся START: оба идут под одним замком набора.
func TestP6StopStartRaceKeepsLastStateRunning(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "race", "a")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldHook := stopStateHook
	stopStateHook = func(string) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	t.Cleanup(func() { stopStateHook = oldHook })

	stopDone := make(chan int, 1)
	go func() {
		stopDone <- e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil).Code
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("STOP не дошёл до шва записи lastState")
	}
	startDone := make(chan int, 1)
	go func() {
		startDone <- e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil).Code
	}()
	// При исправлении START ждёт замок набора и завершается только после STOP.
	select {
	case code := <-startDone:
		startDone <- code
	case <-time.After(700 * time.Millisecond):
	}
	close(release)

	select {
	case code := <-stopDone:
		if code != http.StatusOK {
			t.Fatalf("STOP вернул %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("STOP завис")
	}
	select {
	case code := <-startDone:
		if code != http.StatusOK {
			t.Fatalf("START вернул %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("START завис")
	}
	if got := e.m.store.Set(id).LastState; got != "running" {
		t.Fatalf("lastState = %q, ожидался running (запоздалый STOP затёр START)", got)
	}
	if !e.m.rt.status(e.m.store.Set(id)).Running {
		t.Fatal("набор не работает после STOP/START")
	}
}
