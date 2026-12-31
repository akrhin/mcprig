package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// DELETE старого набора и CREATE нового с тем же id не должны переплетаться:
// запоздалая очистка старого id не удаляет каталог и процесс нового набора.
func TestP6DeleteRecreateSameIDKeepsNewSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "same", "a")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)

	cleanupEntered := make(chan struct{}, 1)
	oldRemove := removeSetDir
	removeSetDir = func(path string) error {
		select {
		case cleanupEntered <- struct{}{}:
		default:
		}
		// Новый набор с тем же id успевает перезаписать servers.json (свежий
		// ключ), только если старт не сериализован с удалением.
		oldCfg, _ := os.ReadFile(filepath.Join(path, "servers.json"))
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if cur, err := os.ReadFile(filepath.Join(path, "servers.json")); err == nil && string(cur) != string(oldCfg) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		return oldRemove(path)
	}
	t.Cleanup(func() { removeSetDir = oldRemove })

	deleteDone := make(chan int, 1)
	go func() {
		deleteDone <- e.do(t, http.MethodDelete, "/api/sets/"+id, nil).Code
	}()
	select {
	case <-cleanupEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE не дошёл до очистки каталога")
	}

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"name": "same", "servers": []string{"a"}, "autostart": true,
	})
	status(t, w, http.StatusCreated)
	created := decode[struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}](t, w)
	if created.ID != id {
		t.Fatalf("новый набор получил id %q, ожидался тот же %q", created.ID, id)
	}
	if code := <-deleteDone; code != http.StatusOK {
		t.Fatalf("DELETE вернул %d, ожидался 200", code)
	}
	newSet := e.m.store.Set(id)
	if newSet == nil {
		t.Fatal("новый набор с тем же id исчез из реестра")
	}
	if newSet.Token != created.Token || created.Token == "" {
		t.Fatalf("ключ нового набора затёрт: got %q, created %q", newSet.Token, created.Token)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json")); err != nil {
		t.Fatalf("каталог нового набора удалён запоздалым DELETE: %v", err)
	}
	if e.m.rt.proc(id) == nil || !e.m.rt.status(newSet).Running {
		t.Fatalf("процесс нового набора не живёт: proc=%v status=%+v", e.m.rt.proc(id) != nil, e.m.rt.status(newSet))
	}
	if !strings.Contains(w.Body.String(), `"running":true`) {
		t.Fatalf("ответ CREATE не показывает работающий набор: %s", w.Body.String())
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
