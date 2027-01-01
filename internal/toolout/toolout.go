// Package toolout keeps the tool-out directory, where truncated answers are
// saved, from growing without bound: age limit, size cap, and a periodic sweep.
package toolout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

const (
	// DefaultTTL is how long a saved answer stays readable.
	DefaultTTL = 24 * time.Hour
	// DefaultMax is the size cap of one tool-out directory.
	DefaultMax = int64(256 << 20)
	// Interval is how often a running process sweeps. Измеренный поток — около
	// 2 МиБ в час на один болтливый сервер, поэтому час давал перелёт потолка в
	// разы между чистками.
	Interval = 10 * time.Minute
	// minAge protects a file a client may still be about to read: eviction by
	// size never touches it. A TTL shorter than this is honoured as asked.
	minAge = 5 * time.Minute
)

// Config is the retention policy for tool-out.
type Config struct {
	TTL time.Duration
	Max int64
}

// AnonymousOwner marks a dump whose caller presented no key: an open set, or
// stdio. Such a dump is readable by a caller that has no key either.
const AnonymousOwner = "anonymous"

// OwnerPath is the sidecar that keeps a dump to the key that asked for it: one
// line, the key fingerprint the counters use and the dump's own token —
// "<fp> <token>". A reader must present both.
func OwnerPath(dump string) string { return strings.TrimSuffix(dump, ".txt") + ".owner" }

// RawPath is the sidecar that marks a full raw CallToolResult dump. Text
// dumps never get it: the dump kind lives in service metadata, not in the
// payload bytes, so user JSON cannot turn a text answer into a typed result.
func RawPath(dump string) string { return strings.TrimSuffix(dump, ".txt") + ".raw" }

// RawDumpKind is the sidecar value written for full raw CallToolResult dumps.
const RawDumpKind = "call_tool_result_v1"

// DumpKindHeader carries the sidecar kind over HTTP /tool-out responses so an
// outer set reads it beside the body, never from the body itself.
const DumpKindHeader = "X-Mcprig-Dump-Kind"

// setIDPattern is the shape a set id may take in a /tool-out path: panel ids
// are [a-z0-9][a-z0-9_-]{0,63}. No slash and no ".." can pass, so the path
// segment needs no escaping.
var setIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidSetID reports whether id can name a set in /tool-out/<set>/<dump>.
func ValidSetID(id string) bool { return setIDPattern.MatchString(id) }

// Base is the data directory this process writes its tool-out into.
func Base() string {
	if dir := os.Getenv("MCPRIG_DATA_DIR"); dir != "" {
		return dir
	}
	// Не os.TempDir(): общий temp пишут все пользователи, и подложенный там
	// симлинк sets/<id>/tool-out уводил бы чистку в чужой каталог.
	return platform.DefaultStateDir()
}

// Dir is where an oversized answer is written; created on first use.
func Dir(base string) string { return filepath.Join(base, "tool-out") }

// FromEnv reads MCPRIG_TOOLOUT_TTL and MCPRIG_TOOLOUT_MAX. A value that does
// not parse is reported back as a warning and the default is used.
func FromEnv() (Config, []string) {
	cfg := Config{TTL: DefaultTTL, Max: DefaultMax}
	var warns []string
	if v := strings.TrimSpace(os.Getenv("MCPRIG_TOOLOUT_TTL")); v != "" {
		switch d, err := time.ParseDuration(v); {
		case err != nil:
			warns = append(warns, fmt.Sprintf("MCPRIG_TOOLOUT_TTL=%q: %v; беру %s", v, err, DefaultTTL))
		case d <= 0:
			warns = append(warns, fmt.Sprintf("MCPRIG_TOOLOUT_TTL=%q: срок должен быть положительным — беру %s", v, DefaultTTL))
		default:
			cfg.TTL = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("MCPRIG_TOOLOUT_MAX")); v != "" {
		switch n, err := ParseSize(v); {
		case err != nil:
			warns = append(warns, fmt.Sprintf("MCPRIG_TOOLOUT_MAX=%q: %v; беру %d байт", v, err, DefaultMax))
		case n <= 0:
			warns = append(warns, fmt.Sprintf("MCPRIG_TOOLOUT_MAX=%q: объём должен быть положительным — беру %d байт", v, DefaultMax))
		default:
			cfg.Max = n
		}
	}
	return cfg, warns
}

// ApplyTransport overrides TTL and Max from transport.toolOutTtl and
// transport.toolOutMax of the set's servers.json. A value that does not parse
// is reported back as a warning and the previous value is kept: the panel's
// environment does not reach its child, so the registry is the only way the
// policy gets there.
func ApplyTransport(cfg Config, ttl, max string) (Config, []string) {
	var warns []string
	if v := strings.TrimSpace(ttl); v != "" {
		switch d, err := time.ParseDuration(v); {
		case err != nil:
			warns = append(warns, fmt.Sprintf("transport.toolOutTtl=%q: %v; беру %s", v, err, cfg.TTL))
		case d <= 0:
			warns = append(warns, fmt.Sprintf("transport.toolOutTtl=%q: срок должен быть положительным — беру %s", v, cfg.TTL))
		default:
			cfg.TTL = d
		}
	}
	if v := strings.TrimSpace(max); v != "" {
		switch n, err := ParseSize(v); {
		case err != nil:
			warns = append(warns, fmt.Sprintf("transport.toolOutMax=%q: %v; беру %d байт", v, err, cfg.Max))
		case n <= 0:
			warns = append(warns, fmt.Sprintf("transport.toolOutMax=%q: объём должен быть положительным — беру %d байт", v, cfg.Max))
		default:
			cfg.Max = n
		}
	}
	return cfg, warns
}

var sizeUnits = map[string]int64{
	"": 1, "b": 1,
	"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10,
	"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20,
	"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30,
}

// ParseSize accepts plain bytes and the K/KiB/M/MiB/G/GiB suffixes.
func ParseSize(s string) (int64, error) {
	lower := strings.ToLower(strings.TrimSpace(s))
	num, unit := lower, ""
	for i := 0; i < len(lower); i++ {
		if lower[i] < '0' || lower[i] > '9' {
			num, unit = lower[:i], lower[i:]
			break
		}
	}
	mult, ok := sizeUnits[unit]
	if !ok {
		return 0, fmt.Errorf("непонятная единица %q: допустимо B, KiB, MiB, GiB", unit)
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("не число: %q", strings.TrimSpace(s))
	}
	if n > (1<<62)/mult {
		return 0, fmt.Errorf("слишком большое значение: %q", strings.TrimSpace(s))
	}
	return n * mult, nil
}

// Report is what one sweep did.
type Report struct {
	Removed int
	Freed   int64
}

// Sweep applies the policy to base/tool-out and every set's tool-out under
// base: the panel shares one data directory with its set proxies.
func Sweep(base string, cfg Config, now time.Time) (Report, error) {
	var rep Report
	var firstErr error
	dirList, dirsErr := dirs(base)
	if dirsErr != nil {
		firstErr = dirsErr
	}
	for _, dir := range dirList {
		r, err := sweepDir(dir, cfg, now)
		rep.Removed += r.Removed
		rep.Freed += r.Freed
		if err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = err
		}
	}
	return rep, firstErr
}

// dirs lists the tool-out directories a process may own: its own and those of
// the sets it supervises. Ошибка чтения sets возвращается вместе со списком:
// найдённые каталоги всё равно чистятся, но молча потерять сбой нельзя.
func dirs(base string) ([]string, error) {
	var out []string
	if realSubdir(base, "tool-out") {
		out = append(out, Dir(base))
	}
	if !realSubdir(base, "sets") {
		return out, nil
	}
	setsDir := filepath.Join(base, "sets")
	setDirs, err := setToolOutDirs(setsDir, readDirHook)
	out = append(out, setDirs...)
	if err != nil {
		return out, fmt.Errorf("tool-out: чтение каталога наборов %q: %w", setsDir, err)
	}
	return out, nil
}

// setToolOutDirs lists the tool-out directories of the sets under setsDir.
// Записи, вернувшиеся вместе с ошибкой чтения, тоже обрабатываются: частичный
// список каталогов всё ещё подлежит чистке.
func setToolOutDirs(setsDir string, readDir func(string) ([]os.DirEntry, error)) ([]string, error) {
	entries, err := readDir(setsDir)
	var out []string
	for _, de := range entries {
		// de.IsDir() у симлинка false: ссылка на каталог сюда не проходит.
		if !de.IsDir() {
			continue
		}
		if realSubdir(setsDir, de.Name(), "tool-out") {
			out = append(out, Dir(filepath.Join(setsDir, de.Name())))
		}
	}
	return out, err
}

// realSubdir проверяет, что base/<parts...> — существующий каталог текущего
// пользователя и на пути нет символических ссылок. base сама не проверяется:
// её задаёт окружение процесса.
func realSubdir(base string, parts ...string) bool {
	cur := base
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsRune(part, os.PathSeparator) {
			return false
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil || !fi.IsDir() || !ownedBySelf(fi) {
			return false
		}
	}
	return true
}

// EnsureDir создаёт tool-out (0700) или проверяет существующий: это настоящий
// каталог текущего пользователя, а не симлинк, и права не шире 0700.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("tool-out: %q не каталог (симлинк?)", dir)
	}
	if !ownedBySelf(fi) {
		return fmt.Errorf("tool-out: каталог %q принадлежит другому пользователю", dir)
	}
	return platform.ProtectDir(dir, 0o700)
}

// TrustedDir проверяет, что dir — настоящий каталог (не симлинк) текущего
// пользователя с правами без group/other, и возвращает канонический путь.
// Читатели выгрузок используют его как доверенный корень: путь маркера не
// должен выводить за пределы такого каталога.
func TrustedDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("tool-out: %q не каталог (симлинк?)", dir)
	}
	if !ownedBySelf(fi) {
		return "", fmt.Errorf("tool-out: каталог %q принадлежит другому пользователю", dir)
	}
	if !securePerm(fi) {
		return "", fmt.Errorf("tool-out: права каталога %q слишком широкие (нужно 0700)", dir)
	}
	return filepath.EvalSymlinks(abs)
}

type entry struct {
	path string
	size int64
	mod  time.Time
}

// removeFile deletes path; a file that is already gone is not an error. Under
// the panel an earlier sweep or a writer abort may have won the race, and the
// absence is the goal — logging ENOENT as a failed removal would be noise.
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeFileHook — точка подмены для теста сбоя удаления; прод-значение — removeFile.
var removeFileHook = removeFile

// readDirHook — точка подмены для теста сбоя обхода каталога; прод-значение — os.ReadDir.
var readDirHook = os.ReadDir

func sweepDir(dir string, cfg Config, now time.Time) (Report, error) {
	list, err := readDirHook(dir)
	if err != nil {
		return Report{}, err
	}
	var rep Report
	var total int64
	var failed int
	var firstErr error
	remove := func(e entry) bool {
		if err := removeFileHook(e.path); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			return false
		}
		_ = removeFileHook(OwnerPath(e.path))
		_ = removeFileHook(RawPath(e.path))
		rep.Removed++
		rep.Freed += e.size
		return true
	}
	fresh := make([]entry, 0, len(list))
	for _, de := range list {
		name := de.Name()
		if de.IsDir() {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			continue // файл исчез между чтением каталога и Lstat
		}
		// Только обычные свои файлы: симлинк не трогаем и его цель тоже.
		if !info.Mode().IsRegular() || !ownedBySelf(info) {
			continue
		}
		if strings.HasSuffix(name, ".owner") || strings.HasSuffix(name, ".raw") {
			// Сирота .owner/.raw без парной .txt: выгрузку уже убрали, и
			// открыть её некому. Парный не трогаем: он ещё нужен выгрузке.
			dump := filepath.Join(dir, strings.TrimSuffix(name, filepath.Ext(name))+".txt")
			if _, err := os.Lstat(dump); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err := removeFileHook(path); err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			}
			continue
		}
		e := entry{path, info.Size(), info.ModTime()}
		// Неудалённый файл остаётся живым: иначе потолок объёма посчитает его
		// освобождённым, и следующий проход не попробует снова.
		if now.Sub(e.mod) > cfg.TTL && remove(e) {
			continue
		}
		fresh = append(fresh, e)
		total += e.size
	}
	if total > cfg.Max {
		// Превышен объём: самые старые первыми, но не моложе minAge — свежий
		// файл может ещё читаться по пути из маркера.
		sort.Slice(fresh, func(i, j int) bool { return fresh[i].mod.Before(fresh[j].mod) })
		for _, e := range fresh {
			if total <= cfg.Max {
				break
			}
			if now.Sub(e.mod) < minAge {
				continue
			}
			if remove(e) {
				total -= e.size
			}
		}
	}
	if failed > 0 {
		return rep, fmt.Errorf("не удалось удалить %d файлов: %w", failed, firstErr)
	}
	return rep, nil
}

// Run sweeps now and then every interval until ctx is done. The returned
// channel closes when the goroutine exits, so a test can wait for it.
func Run(ctx context.Context, base string, cfg Config, interval time.Duration, log *slog.Logger) <-chan struct{} {
	if interval <= 0 {
		interval = Interval
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			sweepAndLog(base, cfg, log)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return done
}

func sweepAndLog(base string, cfg Config, log *slog.Logger) {
	rep, err := Sweep(base, cfg, time.Now())
	if err != nil && log != nil {
		log.Warn("tool-out: чистка", "err", err)
	}
	if rep.Removed > 0 && log != nil {
		log.Info("tool-out: удалено", "файлов", rep.Removed, "байт", rep.Freed)
	}
}

// Usage sums the tool-out files under base and reports the oldest one — the
// next to expire. fs.ErrNotExist means there is no tool-out at all. A sets
// directory read error returns zero totals and that error, not partial sums.
func Usage(base string) (size int64, count int, oldest time.Time, err error) {
	dirList, dirsErr := dirs(base)
	found := false
	for _, dir := range dirList {
		list, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return 0, 0, time.Time{}, err
		}
		found = true
		for _, de := range list {
			if de.IsDir() || strings.HasSuffix(de.Name(), ".owner") || strings.HasSuffix(de.Name(), ".raw") {
				continue // sidecar — не выгрузка: его байты в счёт не идут
			}
			info, err := de.Info()
			if err != nil {
				continue
			}
			count++
			size += info.Size()
			if oldest.IsZero() || info.ModTime().Before(oldest) {
				oldest = info.ModTime()
			}
		}
	}
	if dirsErr != nil {
		return 0, 0, time.Time{}, dirsErr
	}
	if !found {
		return 0, 0, time.Time{}, fs.ErrNotExist
	}
	return size, count, oldest, nil
}
