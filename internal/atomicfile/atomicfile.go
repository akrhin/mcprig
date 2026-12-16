// Package atomicfile replaces a file so a reader never observes a partial one.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// dirSyncer — минимум, нужный от открытого каталога после rename.
type dirSyncer interface {
	Sync() error
	Close() error
}

// openDir — точка подмены для теста сбоя fsync каталога.
var openDir = func(dir string) (dirSyncer, error) { return os.Open(dir) }

// syncDirectory сбрасывает каталог платформенным примитивом; тестовая
// подмена dirSyncer отдаёт свой Sync, чтобы проверить ошибку durability.
func syncDirectory(d dirSyncer) error {
	if f, ok := d.(*os.File); ok {
		return platform.SyncDir(f)
	}
	return d.Sync()
}

// CommittedError — сбой после rename: новый файл уже заменён на диске и виден
// читателям, но durability (fsync каталога) не подтверждена.
type CommittedError struct{ Err error }

func (e *CommittedError) Error() string   { return e.Err.Error() }
func (e *CommittedError) Unwrap() error   { return e.Err }
func (e *CommittedError) Committed() bool { return true }

// Committed сообщает, что ошибка атомарной записи произошла после rename.
// Вызывающий должен считать новое содержимое уже записанным.
func Committed(err error) bool {
	var c interface{ Committed() bool }
	return errors.As(err, &c) && c.Committed()
}

// Write replaces path with data: a temporary file in the same directory, Sync,
// rename over path, then fsync of the directory. The result is 0600 and the
// directory is created with 0700 when missing.
func Write(path string, data []byte) error {
	return replace(path, data, true)
}

// WriteNoSync — то же, что Write, но без fsync: атомарная замена (временный
// файл и rename) сохраняется, а запись не ждёт диска. Цена — падение машины
// может потерять последнюю запись; годится для восстановимых данных, которые
// восстанавливаются не из файла: кэш токенов, снимки, метрики.
func WriteNoSync(path string, data []byte) error {
	return replace(path, data, false)
}

func replace(path string, data []byte, sync bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	// After a successful rename this removes nothing.
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // первична ошибка Write
		return err
	}
	if sync {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close() // первична ошибка Sync
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// На Unix — chmod 0600, на Windows — DACL только для владельца: временный
	// файл защищён до rename, чтобы путь не был открыт ни на мгновение.
	if err := platform.ProtectFile(name, 0o600); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if !sync {
		return nil
	}
	d, err := openDir(dir)
	if err != nil {
		return &CommittedError{Err: err}
	}
	syncErr := syncDirectory(d)
	closeErr := d.Close()
	// ENOTSUP on some filesystems is not a write failure.
	if syncErr != nil && !errors.Is(syncErr, syscall.ENOTSUP) && !errors.Is(syncErr, errors.ErrUnsupported) {
		return &CommittedError{Err: syncErr}
	}
	if closeErr != nil {
		return &CommittedError{Err: closeErr}
	}
	return nil
}
