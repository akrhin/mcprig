package manager

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// portClosed — порт удалённого набора никто не слушает.
func portClosed(t *testing.T, port int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 300*time.Millisecond)
	if err == nil {
		conn.Close()
		t.Fatalf("порт %d удалённого набора слушает", port)
	}
}

// Удаление набора атомарно с запуском: после DELETE старт получает 404 и не
// поднимает процесс (A10).
func TestDeleteSetThenStartNotFound(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSetBody(t, map[string]any{"name": "atomic", "servers": []string{"fake"}, "open": true})
	set := e.m.store.Set(id)
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	if !e.m.rt.status(set).Running {
		t.Fatal("набор не запустился перед удалением")
	}

	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusNotFound)

	// Снимок набора, прочитанный до удаления (как это делает apiSetAction),
	// тоже не повод поднимать процесс: startSet перечитывает реестр под замком.
	if _, err := e.m.startSet(context.Background(), set); err == nil {
		t.Fatal("старт по устаревшему снимку удалённого набора не отклонён")
	} else {
		var he *httpError
		if !errors.As(err, &he) || he.status != http.StatusNotFound {
			t.Fatalf("старт по устаревшему снимку: %v", err)
		}
	}

	if e.m.rt.status(set).Running {
		t.Fatalf("удалённый набор работает: %+v", e.m.rt.status(set))
	}
	if p := e.m.rt.proc(id); p != nil {
		t.Fatalf("в рантайме остался процесс удалённого набора: pid %d", p.pid)
	}
	portClosed(t, set.Port)
}

// DELETE и START одного набора разводятся общим замком: набор либо стартует и
// тут же гасится удалением, либо старт после удаления получает 404. Много
// прогонов, чтобы -race увидел оба порядка.
func TestDeleteSetInterleavesWithStart(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	serve := func(method, path string, ch chan<- *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		ch <- w
	}
	for i := 0; i < 20; i++ {
		id := e.addSetBody(t, map[string]any{
			"name": "race-" + strconv.Itoa(i), "servers": []string{"fake"}, "open": true,
		})
		set := e.m.store.Set(id)

		// Замок набора держит тест: оба запроса встают в очередь на него и
		// после освобождения разбираются в любом порядке.
		l := e.m.rt.SetLock(id)
		l.Lock()
		startCh := make(chan *httptest.ResponseRecorder, 1)
		deleteCh := make(chan *httptest.ResponseRecorder, 1)
		// Порядок постановки в очередь меняется: оба порядка «кто взял замок
		// первым» должны побывать под -race.
		if i%2 == 0 {
			go serve(http.MethodPost, "/api/sets/"+id+"/start", startCh)
			go serve(http.MethodDelete, "/api/sets/"+id, deleteCh)
		} else {
			go serve(http.MethodDelete, "/api/sets/"+id, deleteCh)
			go serve(http.MethodPost, "/api/sets/"+id+"/start", startCh)
		}
		l.Unlock()

		startResp := <-startCh
		deleteResp := <-deleteCh
		if deleteResp.Code != http.StatusOK {
			t.Fatalf("итерация %d: DELETE = %d: %s", i, deleteResp.Code, deleteResp.Body)
		}
		if c := startResp.Code; c != http.StatusOK && c != http.StatusNotFound {
			t.Fatalf("итерация %d: START = %d, ожидался 200 или 404: %s", i, c, startResp.Body)
		}
		if e.m.rt.status(set).Running {
			t.Fatalf("итерация %d: после обоих запросов набор работает", i)
		}
		if p := e.m.rt.proc(id); p != nil {
			t.Fatalf("итерация %d: после обоих запросов остался процесс %d", i, p.pid)
		}
		portClosed(t, set.Port)
	}
}

// Рестарт по снимку, пережившему удаление, получает 404 и не возвращает ни
// процесс, ни каталог с bearer-ключом: тот же A10, но через RESTART.
func TestRestartSetAfterDeleteNotFound(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSetBody(t, map[string]any{"name": "restart-atomic", "servers": []string{"fake"}, "open": true})
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	// Снимок, который apiSetAction читает до замка: по нему рестарт не должен
	// никого поднимать.
	stale := e.m.store.Set(id)
	setDir := filepath.Join(e.m.rt.dataDir, "sets", id)

	// Шаг DELETE под замком набора, затем остальные шаги apiSetDelete.
	l := e.m.rt.SetLock(id)
	l.Lock()
	if err := e.m.store.DeleteSet(id); err != nil {
		l.Unlock()
		t.Fatalf("DeleteSet: %v", err)
	}
	if err := os.RemoveAll(setDir); err != nil {
		l.Unlock()
		t.Fatalf("RemoveAll: %v", err)
	}
	l.Unlock()
	gen := e.m.rt.procGen(id)
	e.m.rt.Stop(stale)
	e.m.health.clear(id)
	e.m.rt.Forget(id, gen)

	if _, err := e.m.RestartSet(context.Background(), stale); err == nil {
		t.Fatal("рестарт по устаревшему снимку удалённого набора не отклонён")
	} else {
		var he *httpError
		if !errors.As(err, &he) || he.status != http.StatusNotFound {
			t.Fatalf("рестарт по устаревшему снимку: %v", err)
		}
	}

	if e.m.rt.status(stale).Running {
		t.Fatalf("удалённый набор работает: %+v", e.m.rt.status(stale))
	}
	if p := e.m.rt.proc(id); p != nil {
		t.Fatalf("в рантайме остался процесс удалённого набора: pid %d", p.pid)
	}
	if _, err := os.Stat(setDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("каталог удалённого набора на диске: %v", err)
	}
}

// DELETE и RESTART одного набора разводятся общим замком: рестарт либо
// успевает поднять набор, который тут же гасит удаление, либо получает 404.
// После обоих запросов каталога на диске нет — он хранит bearer-ключ.
func TestDeleteSetInterleavesWithRestart(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	for i := 0; i < 20; i++ {
		id := e.addSetBody(t, map[string]any{
			"name": "restart-race-" + strconv.Itoa(i), "servers": []string{"fake"}, "open": true,
		})
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		set := e.m.store.Set(id) // снимок до удаления, как в apiSetAction
		setDir := filepath.Join(e.m.rt.dataDir, "sets", id)

		deleteCh := make(chan *httptest.ResponseRecorder, 1)
		restartCh := make(chan error, 1)
		go func() {
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/sets/"+id, nil))
			deleteCh <- w
		}()
		go func() {
			_, err := e.m.RestartSet(context.Background(), set)
			restartCh <- err
		}()
		deleteResp := <-deleteCh
		restartErr := <-restartCh

		if deleteResp.Code != http.StatusOK {
			t.Fatalf("итерация %d: DELETE = %d: %s", i, deleteResp.Code, deleteResp.Body)
		}
		var he *httpError
		if restartErr != nil && (!errors.As(restartErr, &he) || he.status != http.StatusNotFound) {
			t.Fatalf("итерация %d: RESTART = %v, ожидался успешный рестарт или 404", i, restartErr)
		}
		if e.m.store.Set(id) != nil {
			t.Fatalf("итерация %d: строка удалённого набора осталась в реестре", i)
		}
		if p := e.m.rt.proc(id); p != nil {
			t.Fatalf("итерация %d: в рантайме остался процесс %d", i, p.pid)
		}
		if e.m.rt.status(set).Running {
			t.Fatalf("итерация %d: после обоих запросов набор работает", i)
		}
		portClosed(t, set.Port)
		if _, err := os.Stat(setDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("итерация %d: каталог удалённого набора на диске: %v", i, err)
		}
	}
}
