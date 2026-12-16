# internal/platform/

## Responsibility

OS primitives the rest of mcprig needs in different shapes on Linux, macOS and
Windows — nothing domain-specific about MCP or sets. One file pair per OS,
selected by build tags (`platform.go:1-4`).

- `platform.go` — `FileID{CtimeNS, Inode, Volume}`, `ErrLocked`, `ErrInvalidPID`,
  `ErrJobClosed`.
- `lock_{unix,windows}.go` — `LockFile(*os.File) error`, `UnlockFile(*os.File) error`:
  Unix `flock(LOCK_EX|LOCK_NB)`, Windows `LockFileEx` over the whole file with
  `LOCKFILE_FAIL_IMMEDIATELY`; a conflict is `ErrLocked`.
- `fileid_{linux,darwin,windows,other}.go` — `FileIdentity(root *os.Root, name string, info os.FileInfo) (FileID, error)`:
  Linux `syscall.Stat_t.Ctim`, Darwin `Ctimespec`, Windows
  `CreateFile(FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT)` +
  `GetFileInformationByHandle` (`FileIndex`, volume) +
  `GetFileInformationByHandleEx(FileBasicInfo)` (`ChangeTime`); other OSes return
  zero `FileID`.
- `protect_{unix,windows}.go` — `ProtectFile`/`ProtectDir(path string, perm os.FileMode) error`:
  Unix `chmod`; Windows protected DACL for the current user, `SYSTEM` and
  `Administrators` (file: `NO_INHERITANCE`, directory:
  `SUB_CONTAINERS_AND_OBJECTS_INHERIT`). Entries grant `fileAllAccess`
  (`protect_windows.go:84`) = `STANDARD_RIGHTS_REQUIRED|SYNCHRONIZE|0x1FF` —
  `GENERIC_ALL` expanded to file rights — because a generic right in an
  inheritable ACE is doubled by Windows automatic inheritance (three ACE become
  six).
- `paths.go`, `paths_{unix,windows}.go` — `DefaultConfigDir` (`os.UserConfigDir()/mcprig`),
  `DefaultStateDir` (Unix `$XDG_STATE_HOME/mcprig` else `~/.local/state/mcprig`;
  Windows `%LocalAppData%\mcprig`), `DefaultDataDir`.
- `syncdir_{unix,windows}.go` — `SyncDir(*os.File) error`: Unix `fsync`;
  Windows no-op (documented durability boundary for directory renames).
- `childattr_{linux,unix,windows}.go` — `ChildAttr() *syscall.SysProcAttr`:
  Linux `Setpgid` + `Pdeathsig: SIGTERM`; other Unix `Setpgid`; Windows
  `CREATE_NEW_PROCESS_GROUP`.
- `proc_unix.go`, `proc_windows.go` — `KillPID`, `KillGroup`, `TerminateProcess`,
  `Getpgid`, `SignalOf(*os.ProcessState)`, `Job` (`NewJob`/`Adopt`/`Assign`/
  `Terminate`/`Close`): Unix `Setpgid` groups with `kill(-pgid)`; Windows Job
  Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, `TerminateJobObject`,
  `TerminateProcess`.

## Design

- **One interface, two implementations.** Callers (manager runtime, downstream
  group teardown, `toollock`, `atomicfile`, `oauth`, `manager`, `mcpserver`)
  import only `internal/platform`; OS branches live here.
- **Fail-closed identities.** `KillPID`/`KillGroup`/`TerminateProcess` refuse
  `pid <= 1` (`ErrInvalidPID`), so `kill(-1)` or `pgid=1` cannot hit strangers.
  A second holder of a lock gets `ErrLocked`, never a silent retry.
- **Durability boundary is explicit.** `SyncDir` is `fsync` on Unix and a no-op on
  Windows; the comment and docs/decisions record that directory durability after
  rename is not guaranteed on Windows.
- **Job lifecycle.** `Adopt(pid)` is `NewJob` + `Assign`; a failed `Assign` closes
  the job. `Close` is idempotent; on Windows closing the handle kills the tree.

## Flow

Manager start/stop: `lockDataDir` → `LockFile`/`UnlockFile`; `startLocked` →
`ChildAttr` + `Adopt`; `wait`/`killCtx` → `SignalOf`, `KillGroup`/`Terminate`.
Downstream: `guard`/`groupTransport` → `ChildAttr`, `KillGroup`, `SignalOf`,
`Job.Adopt` (Windows). Skills fingerprint: `FileIdentity`. Secrets files:
`ProtectFile`/`ProtectDir`. Atomic writes: `ProtectFile` + `SyncDir`.
