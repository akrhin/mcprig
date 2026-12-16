//go:build windows

package platform

import (
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// KillPID завершает процесс: сигналов в Windows нет, sig игнорируется.
func KillPID(pid int, sig syscall.Signal) error {
	return TerminateProcess(pid)
}

// KillGroup завершает процесс pgid. Группы процессов Windows не убиваются
// сигналом; дерево процессов гасит Job, а здесь для переносимого вызова
// завершается сам процесс.
func KillGroup(pgid int, sig syscall.Signal) error {
	return TerminateProcess(pgid)
}

// TerminateProcess аварийно завершает процесс (TerminateProcess, код 1).
func TerminateProcess(pid int) error {
	if pid <= 1 {
		return ErrInvalidPID
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return os.NewSyscallError("OpenProcess", err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.TerminateProcess(h, 1); err != nil {
		return os.NewSyscallError("TerminateProcess", err)
	}
	return nil
}

// Getpgid на Windows приблизителен: killable групп процессов нет, корень
// группы CREATE_NEW_PROCESS_GROUP — её pid, поэтому возвращается pid (0 —
// текущий процесс).
func Getpgid(pid int) (int, error) {
	if pid < 0 {
		return 0, ErrInvalidPID
	}
	if pid == 0 {
		return os.Getpid(), nil
	}
	return pid, nil
}

// SignalOf: Unix-сигналов на Windows нет — всегда (0, false).
func SignalOf(_ *os.ProcessState) (syscall.Signal, bool) { return 0, false }

// Job — Job Object Windows с JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE: закрытие
// последнего дескриптора гасит все процессы дерева. Методы те же, что у Unix
// Job, поэтому downstream и manager пишутся переносимо.
type Job struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

// NewJob создаёт Job с лимитом KILL_ON_JOB_CLOSE.
func NewJob() (*Job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, os.NewSyscallError("CreateJobObject", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(h)
		return nil, os.NewSyscallError("SetInformationJobObject", err)
	}
	return &Job{handle: h}, nil
}

// Assign включает процесс pid в Job. Процесс открывается с правами
// PROCESS_SET_QUOTA|PROCESS_TERMINATE — их требует AssignProcessToJobObject.
func (j *Job) Assign(pid int) error {
	if pid <= 1 {
		return ErrInvalidPID
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return ErrJobClosed
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return os.NewSyscallError("OpenProcess", err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(j.handle, h); err != nil {
		return os.NewSyscallError("AssignProcessToJobObject", err)
	}
	return nil
}

// Terminate завершает все процессы Job (TerminateJobObject, код 1).
func (j *Job) Terminate() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return ErrJobClosed
	}
	if err := windows.TerminateJobObject(j.handle, 1); err != nil {
		return os.NewSyscallError("TerminateJobObject", err)
	}
	return nil
}

// Close закрывает дескриптор Job; KILL_ON_JOB_CLOSE гасит оставшиеся процессы.
func (j *Job) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	if err := windows.CloseHandle(j.handle); err != nil {
		return os.NewSyscallError("CloseHandle", err)
	}
	j.handle = 0
	return nil
}

// Adopt создаёт Job и включает в него уже запущенный процесс pid.
func Adopt(pid int) (*Job, error) {
	j, err := NewJob()
	if err != nil {
		return nil, err
	}
	if err := j.Assign(pid); err != nil {
		_ = j.Close()
		return nil, err
	}
	return j, nil
}
