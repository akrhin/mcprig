//go:build unix

package platform

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// KillPID посылает сигнал одному процессу. pid <= 1 запрещены.
func KillPID(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return ErrInvalidPID
	}
	if err := syscall.Kill(pid, sig); err != nil {
		return os.NewSyscallError("kill", err)
	}
	return nil
}

// KillGroup посылает сигнал группе процессов pgid (kill(-pgid, sig)).
// Отката на одиночный pgid нет: после ESRCH группы уже нет, а pid мог быть
// переиспользован чужим процессом — сигнал убил бы не свой. pgid <= 1
// запрещены: kill(-1) широковещателен.
func KillGroup(pgid int, sig syscall.Signal) error {
	if pgid <= 1 {
		return ErrInvalidPID
	}
	if err := syscall.Kill(-pgid, sig); err != nil {
		return os.NewSyscallError("kill", err)
	}
	return nil
}

// TerminateProcess завершает процесс аварийно (SIGKILL) — то же поведение,
// что у Windows TerminateProcess.
func TerminateProcess(pid int) error { return KillPID(pid, syscall.SIGKILL) }

// Getpgid возвращает группу процесса; pid 0 — группа вызывающего.
func Getpgid(pid int) (int, error) {
	if pid < 0 {
		return 0, ErrInvalidPID
	}
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		return 0, os.NewSyscallError("getpgid", err)
	}
	return pgid, nil
}

// SignalOf сообщает, умер ли процесс от сигнала, и какой именно. Нормальный
// выход, nil и не-WaitStatus дают (0, false).
func SignalOf(ps *os.ProcessState) (syscall.Signal, bool) {
	if ps == nil {
		return 0, false
	}
	ws, ok := ps.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return 0, false
	}
	return ws.Signal(), true
}

// Job — единая обёртка над деревом процессов: на Unix это группа процессов.
// NewJob + Assign(pid) после старта с ChildAttr (Setpgid), Terminate гасит
// группу SIGKILL; Close тоже гасит оставшихся — как
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE на Windows.
type Job struct {
	mu     sync.Mutex
	pgids  map[int]struct{}
	closed bool
}

// NewJob создаёт пустой Job; процессы добавляет Assign.
func NewJob() (*Job, error) {
	return &Job{pgids: make(map[int]struct{})}, nil
}

// Assign включает процесс (и его группу) в Job. Процесс с ChildAttr — лидер
// своей группы; для чужого берётся его текущая группа.
func (j *Job) Assign(pid int) error {
	if pid <= 1 {
		return ErrInvalidPID
	}
	pgid, err := Getpgid(pid)
	if err != nil {
		return fmt.Errorf("platform: группа процесса %d: %w", pid, err)
	}
	if pgid <= 1 {
		return ErrInvalidPID
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return ErrJobClosed
	}
	j.pgids[pgid] = struct{}{}
	return nil
}

// Terminate гасит все группы Job через SIGKILL.
func (j *Job) Terminate() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return ErrJobClosed
	}
	return j.killLocked()
}

// Close закрывает Job, погасив оставшиеся группы; повторный Close — nil.
func (j *Job) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	err := j.killLocked()
	j.pgids = nil
	return err
}

func (j *Job) killLocked() error {
	var errs []error
	for pgid := range j.pgids {
		if err := KillGroup(pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, err)
		}
	}
	j.pgids = make(map[int]struct{})
	return errors.Join(errs...)
}

// Adopt создаёт Job и включает в него pid (его группу).
func Adopt(pid int) (*Job, error) {
	j, err := NewJob()
	if err != nil {
		return nil, err
	}
	if err := j.Assign(pid); err != nil {
		return nil, err
	}
	return j, nil
}
