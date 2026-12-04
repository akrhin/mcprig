//go:build linux

package manager

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Чужой слушатель на порту набора не выдаётся за поднявшийся набор: порт
// занимается уже после portFree, перед тем как фейковый набор дошёл до bind.
// Раньше старт возвращал успех, потому что waitPort соединялся с чужим
// сокетом.
func TestStartRefusesForeignListener(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "foreign", "fake")
	set := e.m.store.Set(id)

	// Фейковый набор засыпает до exec: у теста есть окно занять порт после
	// portFree и до bind ребёнка.
	wrapper := filepath.Join(t.TempDir(), "slowset")
	script := "#!/bin/sh\nsleep 0.6\nexec " + fakeBin + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.m.rt.cliPath = wrapper

	done := make(chan error, 1)
	go func() {
		_, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers())
		done <- err
	}()

	// Процесс зарегистрирован — portFree позади и порт ещё свободен.
	var ln net.Listener
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.m.rt.mu.Lock()
		p := e.m.rt.procs[id]
		e.m.rt.mu.Unlock()
		if p != nil {
			var err error
			ln, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(set.Port)))
			if err != nil {
				t.Fatalf("занять порт %d после portFree: %v", set.Port, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("процесс набора не зарегистрирован")
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer ln.Close()
	t.Cleanup(func() { e.m.rt.Stop(set) })

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("старт принял чужой слушатель за поднявшийся набор")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("старт не завершился")
	}
}
