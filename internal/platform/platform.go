// Package platform — примитивы ОС, которые mcprig использует по-разному на
// Linux, macOS и Windows: блокировки файлов, идентичность файла (ctime и
// inode), дерево процессов, каталоги состояния/конфигурации, синхронизация
// каталога и защита секретных файлов.
package platform

import "errors"

var (
	// ErrLocked — файл уже удерживает эксклюзивную блокировку другой держатель.
	ErrLocked = errors.New("platform: файл уже заблокирован")
	// ErrInvalidPID — pid/pgid вне допустимого диапазона: 0, 1 и отрицательные
	// запрещены, потому что kill(-1) и kill(-pgid=1) задели бы чужие процессы.
	ErrInvalidPID = errors.New("platform: некорректный pid")
	// ErrJobClosed — операция над уже закрытым Job.
	ErrJobClosed = errors.New("platform: job закрыт")
)

// FileID — идентичность файла для детектора изменений: ctime в наносекундах
// Unix-эпохи, inode (на Windows — FileIndex) и серийный номер тома (Windows;
// на Unix 0).
type FileID struct {
	CtimeNS int64
	Inode   uint64
	Volume  uint64
}
