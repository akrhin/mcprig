// Package atomicfile replaces a file so a reader never observes a partial one.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// dirSyncer — минимум, нужный от открытого каталога после rename.
type dirSyncer interface {
	Sync() error
	Close() error
}

// openDir — точка подмены для теста сбоя fsync каталога.
var openDir = func(dir string) (dirSyncer, error) { return os.Open(dir) }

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
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close() // первична ошибка Chmod
		return err
	}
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
	syncErr := d.Sync()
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
