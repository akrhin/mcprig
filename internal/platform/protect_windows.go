//go:build windows

package platform

import (
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// ProtectFile выставляет права и защищённый DACL: только текущий пользователь,
// SYSTEM и Administrators, без наследования прав родительского каталога.
func ProtectFile(path string, perm os.FileMode) error {
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	if err := setOwnerOnlyDACL(path, windows.NO_INHERITANCE); err != nil {
		return fmt.Errorf("platform: DACL %s: %w", path, err)
	}
	return nil
}

// ProtectDir выставляет права и защищённый DACL каталога: только текущий
// пользователь, SYSTEM и Administrators; ACE наследуются вложенными файлами и
// каталогами, чтобы созданные внутри объекты не получили права родителя.
func ProtectDir(path string, perm os.FileMode) error {
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	if err := setOwnerOnlyDACL(path, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT); err != nil {
		return fmt.Errorf("platform: DACL каталога %s: %w", path, err)
	}
	return nil
}

func setOwnerOnlyDACL(path string, inheritance uint32) error {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("токен пользователя: %w", err)
	}
	userSID, err := tu.User.Sid.Copy()
	if err != nil {
		return fmt.Errorf("SID пользователя: %w", err)
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return fmt.Errorf("SID SYSTEM: %w", err)
	}
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("SID Administrators: %w", err)
	}
	// TrusteeValueFromSID держит указатель на SID без GC-барьера: пиним до
	// конца установки DACL.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	for _, sid := range []*windows.SID{userSID, systemSID, adminsSID} {
		pinner.Pin(sid)
	}
	entries := []windows.EXPLICIT_ACCESS{
		allowEntry(userSID, windows.TRUSTEE_IS_USER, inheritance),
		allowEntry(systemSID, windows.TRUSTEE_IS_GROUP, inheritance),
		allowEntry(adminsSID, windows.TRUSTEE_IS_GROUP, inheritance),
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("ACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		return fmt.Errorf("SetNamedSecurityInfo: %w", err)
	}
	runtime.KeepAlive(entries)
	return nil
}

// fileAllAccess — GENERIC_ALL, уже развёрнутый в права файлового объекта.
// Не GENERIC_ALL: наследуемая ACE с generic-правами на каталоге при
// авто-наследовании SetNamedSecurityInfo раздваивается (inherit-only ACE +
// effective ACE), и вместо трёх ACE в DACL каталога получается шесть.
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

func allowEntry(sid *windows.SID, typ windows.TRUSTEE_TYPE, inheritance uint32) windows.EXPLICIT_ACCESS {
	return windows.EXPLICIT_ACCESS{
		AccessPermissions: fileAllAccess,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  typ,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}
}
