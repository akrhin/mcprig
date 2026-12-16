package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

type fakeDir struct {
	syncErr  error
	closeErr error
}

func (f *fakeDir) Sync() error  { return f.syncErr }
func (f *fakeDir) Close() error { return f.closeErr }

func useOpenDir(t *testing.T, d dirSyncer, err error) {
	t.Helper()
	old := openDir
	openDir = func(string) (dirSyncer, error) { return d, err }
	t.Cleanup(func() { openDir = old })
}

// Фаза 2, п.12: ошибка открытия каталога для fsync возвращается из Write, а не
// проглатывается; WriteNoSync каталог для fsync не открывает.
func TestPhase2WriteReturnsDirOpenError(t *testing.T) {
	useOpenDir(t, nil, errors.New("каталог недоступен для fsync"))

	path := filepath.Join(t.TempDir(), "state.json")
	if err := Write(path, []byte(`{"a":1}`)); err == nil || !strings.Contains(err.Error(), "каталог недоступен для fsync") {
		t.Fatalf("Write err = %v, ждали ошибку открытия каталога", err)
	}
	if err := WriteNoSync(path, []byte(`{"a":2}`)); err != nil {
		t.Fatalf("WriteNoSync не должен открывать каталог для fsync: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != `{"a":2}` {
		t.Fatalf("WriteNoSync содержимое: %q, %v", b, err)
	}
}

// Ошибки fsync/close каталога помечены Committed: файл на диске уже заменён.
func TestPhase2WriteCommittedErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	data := []byte(`{"ok":true}`)

	for _, tc := range []struct {
		name string
		d    *fakeDir
		want string
	}{
		{"sync", &fakeDir{syncErr: errors.New("fsync boom")}, "fsync boom"},
		{"close", &fakeDir{closeErr: errors.New("close boom")}, "close boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useOpenDir(t, tc.d, nil)
			err := Write(path, data)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !Committed(err) {
				t.Fatalf("Write err = %v, committed = %v, ждали Committed с %q", err, Committed(err), tc.want)
			}
			if b, rerr := os.ReadFile(path); rerr != nil || string(b) != string(data) {
				t.Fatalf("файл на диске после ошибки durability: %q, %v", b, rerr)
			}
		})
	}

	t.Run("enotsup ok", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX-only: errno ENOTSUP и fsync каталога; на Windows SyncDir — no-op")
		}
		useOpenDir(t, &fakeDir{syncErr: syscall.ENOTSUP}, nil)
		if err := Write(path, data); err != nil {
			t.Fatalf("ENOTSUP fsync не должен быть ошибкой: %v", err)
		}
	})

	t.Run("pre-rename not committed", func(t *testing.T) {
		bad := filepath.Join(dir, "blocked.json")
		if err := os.Mkdir(bad, 0o700); err != nil {
			t.Fatal(err)
		}
		useOpenDir(t, &fakeDir{}, nil)
		if err := Write(bad, data); err == nil || Committed(err) {
			t.Fatalf("ошибка до rename: err = %v, committed = %v", err, Committed(err))
		}
	})

	t.Run("writesync no openDir", func(t *testing.T) {
		useOpenDir(t, nil, errors.New("openDir не должен вызываться"))
		if err := WriteNoSync(path, data); err != nil {
			t.Fatalf("WriteNoSync: %v", err)
		}
		if Committed(errors.New("plain")) {
			t.Fatal("обычная ошибка не должна считаться Committed")
		}
	})
}
