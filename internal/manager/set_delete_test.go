package manager

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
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
	} else if he, ok := err.(*httpError); !ok || he.status != http.StatusNotFound {
		t.Fatalf("старт по устаревшему снимку: %v", err)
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
