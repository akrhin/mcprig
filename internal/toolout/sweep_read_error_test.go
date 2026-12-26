package toolout

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetToolOutDirsReadError(t *testing.T) {
	got, err := setToolOutDirs(filepath.Join(t.TempDir(), "sets"), func(string) ([]fs.DirEntry, error) {
		return nil, fs.ErrPermission
	})
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v, ждали fs.ErrPermission", err)
	}
	if len(got) != 0 {
		t.Fatalf("dirs = %v, ждали пусто", got)
	}
}

// Частичный список записей, вернувшийся вместе с ошибкой чтения, всё равно
// даёт пригодные каталоги наборов: чистка не должна останавливаться на сбое.
func TestSetToolOutDirsKeepsPartialEntriesOnError(t *testing.T) {
	setsDir := filepath.Join(t.TempDir(), "sets")
	want := Dir(filepath.Join(setsDir, "good"))
	put(t, want, "old.txt", 1, time.Hour)
	if err := os.MkdirAll(filepath.Join(setsDir, "no-tool-out"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(setsDir, "plain-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := setToolOutDirs(setsDir, func(dir string) ([]fs.DirEntry, error) {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return entries, fs.ErrPermission
	})
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v, ждали fs.ErrPermission", err)
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("dirs = %v, ждали [%s]", got, want)
	}
}

// Сбой чтения base/sets не теряется, а чистка своего tool-out и найденных
// каталогов наборов продолжается.
func TestSweepReportsSetsReadErrorAndKeepsCleaning(t *testing.T) {
	base := t.TempDir()
	setsDir := filepath.Join(base, "sets")
	ownOld := put(t, Dir(base), "own.txt", 10, 25*time.Hour)
	setOld := put(t, Dir(filepath.Join(setsDir, "s1")), "set.txt", 10, 25*time.Hour)

	old := readDirHook
	t.Cleanup(func() { readDirHook = old })
	readDirHook = func(dir string) ([]fs.DirEntry, error) {
		if dir == setsDir {
			entries, err := old(dir)
			if err != nil {
				return nil, err
			}
			return entries, &fs.PathError{Op: "readdir", Path: dir, Err: fs.ErrPermission}
		}
		return old(dir)
	}

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err == nil {
		t.Fatalf("ошибка чтения sets потерялась, отчёт: %+v", rep)
	}
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), setsDir) {
		t.Fatalf("ошибка = %v, ждали путь %s и fs.ErrPermission", err, setsDir)
	}
	if rep.Removed != 2 {
		t.Fatalf("удалено %d, ждали 2 (свой tool-out и каталог набора)", rep.Removed)
	}
	for _, p := range []string{ownOld, setOld} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("%s не удалён: %v", p, statErr)
		}
	}
}

func TestSweepAndLogWarnsOnSetsReadError(t *testing.T) {
	base := t.TempDir()
	setsDir := filepath.Join(base, "sets")
	if err := os.MkdirAll(setsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	old := readDirHook
	t.Cleanup(func() { readDirHook = old })
	readDirHook = func(dir string) ([]fs.DirEntry, error) {
		if dir == setsDir {
			return nil, &fs.PathError{Op: "readdir", Path: dir, Err: fs.ErrPermission}
		}
		return old(dir)
	}

	var buf bytes.Buffer
	sweepAndLog(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, slog.New(slog.NewTextHandler(&buf, nil)))
	out := buf.String()
	if !strings.Contains(out, "tool-out: чистка") || !strings.Contains(out, setsDir) || !strings.Contains(out, "permission denied") {
		t.Fatalf("нет Warn о сбое чтения sets в логе:\n%s", out)
	}
}

func TestUsageReportsSetsReadError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ownTool bool
	}{
		{"own tool-out present", true},
		{"own tool-out absent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			setsDir := filepath.Join(base, "sets")
			if tc.ownTool {
				put(t, Dir(base), "a.txt", 5, time.Hour)
			}
			if err := os.MkdirAll(filepath.Join(setsDir, "s1", "tool-out"), 0o700); err != nil {
				t.Fatal(err)
			}

			old := readDirHook
			t.Cleanup(func() { readDirHook = old })
			readDirHook = func(dir string) ([]fs.DirEntry, error) {
				if dir == setsDir {
					return nil, &fs.PathError{Op: "readdir", Path: dir, Err: fs.ErrPermission}
				}
				return old(dir)
			}

			_, _, _, err := Usage(base)
			if err == nil {
				t.Fatal("ошибка чтения sets потерялась в Usage")
			}
			if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), setsDir) {
				t.Fatalf("ошибка = %v, ждали путь %s и fs.ErrPermission", err, setsDir)
			}
		})
	}
}

func TestUsageErrNotExistWhenNothingExists(t *testing.T) {
	if _, _, _, err := Usage(t.TempDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, ждали fs.ErrNotExist", err)
	}
}
