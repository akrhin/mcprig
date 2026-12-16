//go:build linux

package manager

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
)

// startLocked обязан передать набору read-конец pipe сторожа (fd 3) и env с
// его номером: без этого pipe-сторож в serve не сработает. Проверяем по
// /proc живого процесса набора.
func TestStartLockedPassesWatchdogPipe(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "wd", "fake")
	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт набора: %v", err)
	}
	p := e.m.rt.proc(id)
	if p == nil {
		t.Fatal("процесс набора не зарегистрирован")
	}
	envBody, err := os.ReadFile("/proc/" + strconv.Itoa(p.pid) + "/environ")
	if err != nil {
		t.Fatalf("environ набора: %v", err)
	}
	if !bytes.Contains(envBody, []byte(parentWatchdogEnv+"=3")) {
		t.Fatalf("в окружении набора нет %s=3", parentWatchdogEnv)
	}
	link, err := os.Readlink("/proc/" + strconv.Itoa(p.pid) + "/fd/3")
	if err != nil {
		t.Fatalf("fd 3 набора: %v", err)
	}
	if !strings.HasPrefix(link, "pipe:") {
		t.Fatalf("fd 3 набора = %q, ожидался pipe", link)
	}
	if p.watchdog == nil {
		t.Fatal("родитель не держит write-конец pipe сторожа")
	}
}
