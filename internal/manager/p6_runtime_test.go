package manager

import (
	"errors"
	"net/http"
	"os"
	"testing"
)

// После ротации wait обязан закрыть текущий файл лога, а не первоначальный
// fd: иначе последний файл остаётся открытым после выхода набора.
func TestP6WaitClosesCurrentLogAfterRotation(t *testing.T) {
	requirePOSIX(t, "ротация переименовывает открытый файл")
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "log", "a")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	set := e.m.store.Set(id)
	p := e.m.rt.proc(id)
	if p == nil || p.writer == nil {
		t.Fatalf("процесс или logWriter не создан: %+v", p)
	}

	var opened *os.File
	oldOpen := openLog
	openLog = func(path string) (*os.File, error) {
		f, err := oldOpen(path)
		if err == nil {
			opened = f
		}
		return f, err
	}
	t.Cleanup(func() { openLog = oldOpen })

	p.writer.mu.Lock()
	initial := p.writer.file
	p.writer.rotate()
	last := p.writer.file
	p.writer.mu.Unlock()
	if last == nil || last == initial {
		t.Fatalf("ротация не заменила файл: initial=%v last=%v", initial, last)
	}
	if opened != last {
		t.Fatalf("шов openLog захватил не тот файл: opened=%v last=%v", opened, last)
	}

	e.m.rt.Stop(set)
	if _, err := last.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("последний файл лога остался открыт после выхода набора: %v", err)
	}
}
