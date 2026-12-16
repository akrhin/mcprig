//go:build windows

package downstream

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/akrhin/mcprig/internal/config"
)

// Хвост сервера может содержать токены из env: и файл, и каталог обязаны
// получить защищённый DACL (пользователь, SYSTEM, Administrators).
func TestServerLogsWindowsProtectedDACL(t *testing.T) {
	logs := NewServerLogs(t.TempDir(), nil)
	defer logs.Close()
	if w := logs.Writer(&config.Server{Name: "srv"}); w == nil {
		t.Fatal("Writer вернул nil")
	}
	path := ServerLogPath(logs.setDir, "srv")
	checkProtectedDACL(t, path)
	checkProtectedDACL(t, filepath.Dir(path))
}

func checkProtectedDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo %s: %v", path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatalf("Control: %v", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s: DACL не помечен защищённым", path)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}
	if dacl == nil || dacl.AceCount != 3 {
		t.Fatalf("%s: DACL %v, ждали 3 ACE", path, dacl)
	}
	got := map[string]bool{}
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce %d: %v", i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("%s: ACE %d не ACCESS_ALLOWED", path, i)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		got[sid.String()] = true
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	for _, sid := range []string{tu.User.Sid.String(), "S-1-5-18", "S-1-5-32-544"} {
		if !got[sid] {
			t.Fatalf("%s: в DACL нет %s: %v", path, sid, got)
		}
	}
	if len(got) != 3 {
		t.Fatalf("%s: лишние SID в DACL: %v", path, got)
	}
}
