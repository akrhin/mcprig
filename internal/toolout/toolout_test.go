package toolout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// put creates a file of n bytes in dir and backdates its mtime by age.
func put(t *testing.T, dir, name string, n int, age time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFromEnvGarbageKeepsDefaults(t *testing.T) {
	t.Setenv("MCPRIG_TOOLOUT_TTL", "24 часов")
	t.Setenv("MCPRIG_TOOLOUT_MAX", "много")
	cfg, warns := FromEnv()
	if cfg.TTL != DefaultTTL || cfg.Max != DefaultMax {
		t.Fatalf("мусор подменил умолчания: %+v", cfg)
	}
	if len(warns) != 2 || !strings.Contains(warns[0], "MCPRIG_TOOLOUT_TTL") || !strings.Contains(warns[1], "MCPRIG_TOOLOUT_MAX") {
		t.Fatalf("нет внятных предупреждений: %q", warns)
	}
}

func TestFromEnvValues(t *testing.T) {
	t.Setenv("MCPRIG_TOOLOUT_TTL", "90m")
	t.Setenv("MCPRIG_TOOLOUT_MAX", "1MiB")
	cfg, warns := FromEnv()
	if len(warns) != 0 || cfg.TTL != 90*time.Minute || cfg.Max != 1<<20 {
		t.Fatalf("cfg=%+v warns=%q", cfg, warns)
	}
	if _, err := ParseSize("2048"); err != nil {
		t.Fatalf("простое число байт: %v", err)
	}
	if _, err := ParseSize("-5"); err == nil {
		t.Fatal("отрицательный объём принят")
	}
}

func TestApplyTransportOverrides(t *testing.T) {
	cfg, warns := ApplyTransport(Config{TTL: DefaultTTL, Max: DefaultMax}, "3h", "1MiB")
	if len(warns) != 0 || cfg.TTL != 3*time.Hour || cfg.Max != 1<<20 {
		t.Fatalf("cfg=%+v warns=%q", cfg, warns)
	}
	cfg, warns = ApplyTransport(cfg, "кривой срок", "0")
	if cfg.TTL != 3*time.Hour || cfg.Max != 1<<20 {
		t.Fatalf("мусор подменил значения: %+v", cfg)
	}
	if len(warns) != 2 || !strings.Contains(warns[0], "toolOutTtl") || !strings.Contains(warns[1], "toolOutMax") {
		t.Fatalf("нет внятных предупреждений: %q", warns)
	}
}

// Файла уже нет — это не сбой: чистка проиграла гонку, и её цель достигнута.
func TestRemoveFileIgnoresNotExist(t *testing.T) {
	if err := removeFile(filepath.Join(t.TempDir(), "gone.txt")); err != nil {
		t.Fatalf("ENOENT посчитан ошибкой: %v", err)
	}
}

func TestSweepRemovesByTTL(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	old := put(t, dir, "old.txt", 10, 25*time.Hour)
	fresh := put(t, dir, "fresh.txt", 10, time.Minute)

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 1 || rep.Freed != 10 {
		t.Fatalf("отчёт: %+v", rep)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("старый файл на месте: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("свежий файл удалён: %v", err)
	}
}

// Отпечаток уходит вместе со своей выгрузкой; .owner без парного .txt — сирота,
// его выметает тот же проход. Парный отпечаток живой выгрузки остаётся.
func TestSweepRemovesOwnerWithDump(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	old := put(t, dir, "old.txt", 10, 25*time.Hour)
	put(t, dir, "old.owner", 7, 26*time.Hour)
	fresh := put(t, dir, "fresh.txt", 5, time.Minute)
	put(t, dir, "fresh.owner", 7, time.Minute)
	orphan := put(t, dir, "orphan.owner", 500, time.Minute)

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 1 || rep.Freed != 10 {
		t.Fatalf("отчёт: %+v", rep)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("старый файл на месте: %v", err)
	}
	if _, err := os.Stat(OwnerPath(old)); !os.IsNotExist(err) {
		t.Fatalf("отпечаток без выгрузки остался: %v", err)
	}
	if _, err := os.Stat(OwnerPath(fresh)); err != nil {
		t.Fatalf("отпечаток живой выгрузки удалён: %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("осиротевший .owner остался: %v", err)
	}
}

// Свежий файл может читаться прямо сейчас: размерный проход его не трогает,
// даже когда каталог всё равно больше лимита.
func TestSweepBySizeKeepsRecent(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	oldA := put(t, dir, "a.txt", 100, 2*time.Hour)
	oldB := put(t, dir, "b.txt", 100, time.Hour)
	young := put(t, dir, "young.txt", 100, time.Minute)

	rep, err := Sweep(base, Config{TTL: 100 * time.Hour, Max: 50}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 2 {
		t.Fatalf("должны уйти только старые, отчёт: %+v", rep)
	}
	for _, path := range []string{oldA, oldB} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s на месте", path)
		}
	}
	if _, err := os.Stat(young); err != nil {
		t.Fatalf("файл моложе 5 минут удалён: %v", err)
	}
}

func TestSweepCoversSetDirs(t *testing.T) {
	base := t.TempDir()
	setDir := Dir(filepath.Join(base, "sets", "main"))
	old := put(t, setDir, "old.txt", 10, 25*time.Hour)

	if _, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("каталог набора не почищен: %v", err)
	}
}

// Ошибка обхода каталога не должна прятаться: ретенция, которая молча не
// работает, — это растущий диск. Ошибка едет в результат, а остальные каталоги
// дочищаются. Сбой чтения подставлен швом readDirHook, чтобы тест не зависел
// от прав/поведения ФС на Windows.
func TestSweepReportsUnreadableSetDir(t *testing.T) {
	base := t.TempDir()
	setDir := Dir(filepath.Join(base, "sets", "s1"))
	stuck := put(t, setDir, "stuck.txt", 10, 25*time.Hour)
	free := put(t, Dir(base), "free.txt", 10, 25*time.Hour)

	old := readDirHook
	t.Cleanup(func() { readDirHook = old })
	readDirHook = func(dir string) ([]fs.DirEntry, error) {
		if dir == setDir {
			return nil, &fs.PathError{Op: "readdir", Path: dir, Err: errors.New("injected unreadable dir")}
		}
		return old(dir)
	}

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err == nil {
		t.Fatalf("ошибка обхода потерялась, отчёт: %+v", rep)
	}
	if msg := err.Error(); !strings.Contains(msg, "injected unreadable dir") || !strings.Contains(msg, setDir) {
		t.Fatalf("ошибка = %v, ждали путь %s и injected unreadable dir", err, setDir)
	}
	if rep.Removed != 1 {
		t.Fatalf("удалено %d, ждали 1 (почищенный каталог)", rep.Removed)
	}
	if _, statErr := os.Stat(stuck); statErr != nil {
		t.Fatalf("файл нечитаемого каталога бесследно исчез: %v", statErr)
	}
	if _, statErr := os.Stat(free); !os.IsNotExist(statErr) {
		t.Fatalf("соседний каталог не дочищен: %v", statErr)
	}
}

// Неудачное удаление не должно прятаться: ретенция, которая молча не работает,
// — это растущий диск. Ошибка едет в результат, а остальные файлы дочищаются.
func TestSweepReportsRemoveFailure(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	stuck := put(t, dir, "stuck.txt", 10, 25*time.Hour)
	free := put(t, dir, "free.txt", 10, 25*time.Hour)

	old := removeFileHook
	t.Cleanup(func() { removeFileHook = old })
	removeFileHook = func(path string) error {
		if path == stuck {
			return errors.New("injected remove failure")
		}
		return old(path)
	}

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err == nil {
		t.Fatalf("ошибка удаления потерялась, отчёт: %+v", rep)
	}
	if !strings.Contains(err.Error(), "не удалось удалить 1") {
		t.Fatalf("ошибка = %v", err)
	}
	if rep.Removed != 1 {
		t.Fatalf("удалено %d, ждали 1 (почищенный каталог)", rep.Removed)
	}
	if _, statErr := os.Stat(stuck); statErr != nil {
		t.Fatalf("неудалённый файл исчез из отчёта о живых: %v", statErr)
	}
	if _, statErr := os.Stat(free); !os.IsNotExist(statErr) {
		t.Fatalf("соседний каталог не дочищен: %v", statErr)
	}
}

// Запись и чистка идут одновременно: ни один только что созданный файл не
// пропадает, старый при этом уходит.
func TestSweepWhileWriting(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	stale := put(t, dir, "stale.txt", 200, 2*time.Hour)
	cfg := Config{TTL: 24 * time.Hour, Max: 100}

	const n = 40
	paths := make([]string, n)
	var wg sync.WaitGroup
	var werr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < n; i++ {
			path := filepath.Join(dir, fmt.Sprintf("new-%02d.txt", i))
			if err := os.WriteFile(path, make([]byte, 50), 0o600); err != nil {
				werr = err
				return
			}
			paths[i] = path
		}
	}()
	for i := 0; i < 20; i++ {
		if _, err := Sweep(base, cfg, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if werr != nil {
		t.Fatalf("запись: %v", werr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("старый файл не удалён: %v", err)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("свежий файл пропал во время записи: %v", err)
		}
	}
}

// Run чистит сразу и живёт до отмены ctx: горутина не утекает.
func TestRunSweepsAndStops(t *testing.T) {
	base := t.TempDir()
	old := put(t, Dir(base), "old.txt", 10, 25*time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := Run(ctx, base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, 20*time.Millisecond, slog.New(slog.DiscardHandler))

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(old); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("стартовый проход не удалил старый файл")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("горутина чистки не завершилась после отмены")
	}
}

// MCP-01: без MCPRIG_DATA_DIR база — каталог состояния, а не общий os.TempDir,
// куда соседний пользователь/процесс может подложить симлинк.
func TestBaseWithoutEnvUsesStateDirNotTemp(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", "")
	if got, want := Base(), platform.DefaultStateDir(); got != want {
		t.Fatalf("Base() = %q, ждали каталог состояния %q", got, want)
	}
	if Base() == os.TempDir() {
		t.Fatalf("Base() по-прежнему указывает на общий temp %q", os.TempDir())
	}
	t.Setenv("MCPRIG_DATA_DIR", "/data/mcprig")
	if got := Base(); got != "/data/mcprig" {
		t.Fatalf("Base() = %q, ждали MCPRIG_DATA_DIR", got)
	}
}

// MCP-01: симлинк на месте tool-out или в пути набора уводит чистку в чужой
// каталог; sweep обязан не следовать симлинкам и не трогать файлы жертвы.
func TestSweepDoesNotFollowSymlinkedToolOutDirs(t *testing.T) {
	victimFile := func(t *testing.T, dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "victim.txt")
		if err := os.WriteFile(p, []byte("victim"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{TTL: time.Hour, Max: 1 << 20}

	cases := []struct {
		name string
		link func(t *testing.T, base, victimDir string)
	}{
		{"own tool-out symlink", func(t *testing.T, base, victimDir string) {
			if err := os.Symlink(victimDir, Dir(base)); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}},
		{"set tool-out symlink", func(t *testing.T, base, victimDir string) {
			setDir := filepath.Join(base, "sets", "evil")
			if err := os.MkdirAll(setDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victimDir, Dir(setDir)); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}},
		{"sets symlink", func(t *testing.T, base, victimDir string) {
			parent := filepath.Dir(filepath.Dir(victimDir))
			if err := os.Symlink(parent, filepath.Join(base, "sets")); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			victimDir := filepath.Join(t.TempDir(), "parent", "evil", "tool-out")
			tc.link(t, base, victimDir)
			victim := victimFile(t, victimDir)
			rep, _ := Sweep(base, cfg, time.Now())
			if _, err := os.Lstat(victim); err != nil {
				t.Fatalf("файл жертвы удалён через симлинк: %v", err)
			}
			if rep.Removed != 0 {
				t.Fatalf("отчёт насчитал удаление в чужом каталоге: %+v", rep)
			}
		})
	}
}

// R10 item 2: the .raw dump-kind sidecar dies with its dump, an orphan .raw is
// swept, and Usage counts only the dump bodies.
func TestSweepRemovesRawSidecarWithDump(t *testing.T) {
	base := t.TempDir()
	dir := Dir(base)
	old := put(t, dir, "old.txt", 10, 25*time.Hour)
	put(t, dir, "old.owner", 7, 26*time.Hour)
	put(t, dir, "old.raw", 20, 26*time.Hour)
	fresh := put(t, dir, "fresh.txt", 5, time.Minute)
	put(t, dir, "fresh.owner", 7, time.Minute)
	put(t, dir, "fresh.raw", 20, time.Minute)
	orphan := put(t, dir, "orphan.raw", 20, time.Minute)

	rep, err := Sweep(base, Config{TTL: 24 * time.Hour, Max: 1 << 20}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 1 || rep.Freed != 10 {
		t.Fatalf("отчёт: %+v", rep)
	}
	for _, path := range []string{old, OwnerPath(old), RawPath(old), orphan} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s остался: %v", path, err)
		}
	}
	for _, path := range []string{fresh, OwnerPath(fresh), RawPath(fresh)} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s удалён: %v", path, err)
		}
	}
	size, count, _, err := Usage(base)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || size != 5 {
		t.Fatalf("Usage = size %d count %d, want 5/1 (sidecar не считается)", size, count)
	}
}
