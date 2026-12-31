package registry

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// R8 6a: while AddSetAfter runs its cleanup callback outside Store.mu, the
// validated id and port stay reserved: a competing create on the same port (or
// id) is rejected, and a callback error releases the reservation so a retry
// with the same id and port publishes normally.
func TestP6R8CreateReservationBlocksConcurrentPortAndReleases(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["x"]}`)
	port := freePort(t)

	entered := make(chan struct{})
	release := make(chan struct{})
	released := false
	unblock := func() {
		if !released {
			released = true
			close(release)
		}
	}
	t.Cleanup(unblock)

	firstDone := make(chan error, 1)
	go func() {
		_, err := store.AddSetAfter([]byte(`{"name":"a","servers":["fs"],"port":`+strconv.Itoa(port)+`}`), func(*Set) error {
			close(entered)
			<-release
			return nil
		})
		firstDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		unblock()
		t.Fatal("AddSetAfter не дошёл дошва очистки")
	}

	if _, err := store.AddSetAfter([]byte(`{"name":"b","servers":["fs"],"port":`+strconv.Itoa(port)+`}`), nil); err == nil ||
		!errors.Is(err, ErrPortBusy) || !strings.Contains(err.Error(), "занят") {
		unblock()
		t.Fatalf("второй CREATE на резервированный порт = %v, ждали отказ «занят»", err)
	}
	if _, err := store.AddSetAfter([]byte(`{"name":"a","servers":["fs"],"port":`+strconv.Itoa(freePort(t, port))+`}`), nil); err == nil ||
		!strings.Contains(err.Error(), "уже есть") {
		unblock()
		t.Fatalf("второй CREATE с резервированным id = %v, ждали отказ «уже есть»", err)
	}
	if got := store.Set("b"); got != nil {
		unblock()
		t.Fatalf("набор b опубликован под чужим резервом: %+v", got)
	}

	unblock()
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("первый CREATE не завершился после release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("первый CREATE завис после release")
	}
	if got := store.Set("a"); got == nil || got.Port != port {
		t.Fatalf("набор a не опубликован после release: %+v", got)
	}
	if got := store.Set("b"); got != nil {
		t.Fatalf("набор b всё же появился: %+v", got)
	}

	// Ошибка callback обязана освободить и id, и порт: повтор с теми же
	// значениями должен публиковаться без обхода резерва.
	port2 := freePort(t, port)
	cleanupErr := errors.New("cleanup failed")
	if _, err := store.AddSetAfter([]byte(`{"name":"c","servers":["fs"],"port":`+strconv.Itoa(port2)+`}`), func(*Set) error {
		return cleanupErr
	}); !errors.Is(err, cleanupErr) {
		t.Fatalf("CREATE с ошибкой callback = %v, ждали cleanupErr", err)
	}
	if got := store.Set("c"); got != nil {
		t.Fatalf("набор c опубликован при ошибке callback: %+v", got)
	}
	got, err := store.AddSetAfter([]byte(`{"name":"c","servers":["fs"],"port":`+strconv.Itoa(port2)+`}`), nil)
	if err != nil || got == nil || got.ID != "c" || got.Port != port2 {
		t.Fatalf("повтор CREATE после ошибки callback = (%+v, %v), ждали публикацию c", got, err)
	}
}
