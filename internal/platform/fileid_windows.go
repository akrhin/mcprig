//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileBasicInfo — FILE_BASIC_INFO: времена в 100-нс интервалах с 1601 года.
// Явный хвост до 40 байт: столько занимает структура WinAPI и на 32-битной
// архитектуре, где int64 в Go выровнен по 4.
type fileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

// FileIdentity читает ChangeTime, FileIndex и серийный номер тома WinAPI для
// файла, каталога или reparse-точки. Открытие идёт с FILE_FLAG_OPEN_REPARSE_POINT
// (симлинк не раскрывается и не роняет отпечаток) и FILE_FLAG_BACKUP_SEMANTICS
// (каталоги открываются дескриптором). info не используется: os.FileInfo на
// Windows не несёт ctime и индекса.
func FileIdentity(root *os.Root, name string, info os.FileInfo) (FileID, error) {
	path := name
	if root != nil {
		// Граница root сохраняется: путь внутри root относительный и без "..",
		// иначе join(root.Name(), name) вышел бы за пределы каталога скиллов.
		if !filepath.IsLocal(name) {
			return FileID{}, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
		}
		path = filepath.Join(root.Name(), name)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return FileID{}, err
	}
	h, err := windows.CreateFile(
		p,
		windows.FILE_GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return FileID{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var bh windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &bh); err != nil {
		return FileID{}, os.NewSyscallError("GetFileInformationByHandle", err)
	}
	var basic fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return FileID{}, os.NewSyscallError("GetFileInformationByHandleEx", err)
	}
	ft := windows.Filetime{
		LowDateTime:  uint32(uint64(basic.ChangeTime)),
		HighDateTime: uint32(uint64(basic.ChangeTime) >> 32),
	}
	return FileID{
		CtimeNS: ft.Nanoseconds(),
		Inode:   uint64(bh.FileIndexHigh)<<32 | uint64(bh.FileIndexLow),
		Volume:  uint64(bh.VolumeSerialNumber),
	}, nil
}
