package toolout

import (
	"bytes"
	"encoding/json"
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
	sweepAndLog(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, slog.New(slog.NewJSONHandler(&buf, nil)))
	out := buf.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		t.Fatalf("записей в логе %d, ждали 1 (Warn):\n%s", len(lines), out)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("лог не JSON: %v\n%s", err, out)
	}
	if rec["level"] != "WARN" || rec["msg"] != "tool-out: чистка" {
		t.Fatalf("нет Warn о сбое чтения sets в логе: %v", rec)
	}
	errStr, ok := rec["err"].(string)
	if !ok {
		t.Fatalf("в записи Warn нет текста ошибки: %v", rec)
	}
	if !strings.Contains(errStr, setsDir) || !strings.Contains(errStr, fs.ErrPermission.Error()) {
		t.Fatalf("ошибка в логе = %q, ждали путь %s и %s", errStr, setsDir, fs.ErrPermission.Error())
	}
}

// Чистый пустой dataDir без sets и tool-out не даёт ни ошибок, ни логов.
func TestSweepAndLogSilentOnEmptyBase(t *testing.T) {
	base := t.TempDir()
	cfg := Config{TTL: time.Hour, Max: 1 << 20}
	rep, err := Sweep(base, cfg, time.Now())
	if err != nil || rep.Removed != 0 {
		t.Fatalf("Sweep пустого dataDir: rep=%+v err=%v", rep, err)
	}
	var buf bytes.Buffer
	sweepAndLog(base, cfg, slog.New(slog.NewJSONHandler(&buf, nil)))
	if len(buf.Bytes()) != 0 {
		t.Fatalf("шум в логе на пустом dataDir: %s", buf.String())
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
