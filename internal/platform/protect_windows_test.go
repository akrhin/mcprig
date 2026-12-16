//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestProtectFileWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("запись файла: %v", err)
	}
	if err := ProtectFile(path, 0o600); err != nil {
		t.Fatalf("ProtectFile: %v", err)
	}

	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatalf("Control: %v", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("DACL не помечен защищённым (SE_DACL_PROTECTED)")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}
	if dacl == nil {
		t.Fatal("DACL отсутствует")
	}
	if dacl.AceCount != 3 {
		t.Fatalf("ACE %d, ждали 3 (пользователь, SYSTEM, Administrators)", dacl.AceCount)
	}

	got := make(map[string]bool, dacl.AceCount)
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce %d: %v", i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("ACE %d: тип %d, ждали ACCESS_ALLOWED", i, ace.Header.AceType)
		}
		if ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
			t.Fatalf("ACE %d унаследован, а DACL защищён", i)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		got[sid.String()] = true
	}

	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	want := []string{tu.User.Sid.String(), "S-1-5-18", "S-1-5-32-544"}
	for _, sid := range want {
		if !got[sid] {
			t.Fatalf("в DACL нет %s; есть %v", sid, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("лишние SID в DACL: %v", got)
	}
}

func TestProtectDirWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := ProtectDir(dir, 0o700); err != nil {
		t.Fatalf("ProtectDir: %v", err)
	}
	control, dacl := namedDACL(t, dir)
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s: DACL не помечен защищённым (SE_DACL_PROTECTED)", dir)
	}
	wantSIDs(t, dir, daclSIDs(t, dir, dacl, true))

	// Наследование: файл, созданный внутри защищённого каталога, получает те же
	// три ACE с флагом INHERITED_ACE и без лишних SID.
	child := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(child, []byte("x"), 0o600); err != nil {
		t.Fatalf("запись файла: %v", err)
	}
	_, childDACL := namedDACL(t, child)
	wantSIDs(t, child, daclSIDs(t, child, childDACL, false))
}

func namedDACL(t *testing.T, path string) (windows.SECURITY_DESCRIPTOR_CONTROL, *windows.ACL) {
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
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}
	if dacl == nil {
		t.Fatalf("%s: DACL отсутствует", path)
	}
	return control, dacl
}

// daclSIDs проверяет три ACE; для каталога — флаги наследования, для
// унаследованного файла — пометку INHERITED_ACE.
func daclSIDs(t *testing.T, path string, dacl *windows.ACL, dir bool) map[string]bool {
	t.Helper()
	if dacl.AceCount != 3 {
		t.Fatalf("%s: ACE %d, ждали 3 (пользователь, SYSTEM, Administrators)", path, dacl.AceCount)
	}
	got := make(map[string]bool, dacl.AceCount)
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("%s: GetAce %d: %v", path, i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("ACE %d: тип %d, ждали ACCESS_ALLOWED", i, ace.Header.AceType)
		}
		if dir {
			const want = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
			if ace.Header.AceFlags&want != want {
				t.Fatalf("%s: ACE %d флаги %#x, ждали OBJECT|CONTAINER_INHERIT", path, i, ace.Header.AceFlags)
			}
			if ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
				t.Fatalf("%s: ACE %d унаследован, а DACL защищён", path, i)
			}
		} else if ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
			t.Fatalf("%s: ACE %d не унаследован от каталога", path, i)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		got[sid.String()] = true
	}
	return got
}

func wantSIDs(t *testing.T, path string, got map[string]bool) {
	t.Helper()
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	want := []string{tu.User.Sid.String(), "S-1-5-18", "S-1-5-32-544"}
	for _, sid := range want {
		if !got[sid] {
			t.Fatalf("%s: в DACL нет %s; есть %v", path, sid, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s: лишние SID в DACL: %v", path, got)
	}
}
