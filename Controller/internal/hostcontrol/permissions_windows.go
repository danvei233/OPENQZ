package hostcontrol

import (
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func CheckDirectory(path string) error { return checkACL(path, true) }
func CheckFile(path string) error      { return checkACL(path, false) }

func replaceIdentity(src, dest string) error {
	a, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func checkACL(path string, directory bool) error {
	allowed := func(s *windows.SID) bool {
		return s.IsWellKnown(windows.WinLocalSystemSid) || s.IsWellKnown(windows.WinBuiltinAdministratorsSid)
	}
	for p := path; ; p = filepath.Dir(p) {
		n, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return err
		}
		attr, err := windows.GetFileAttributes(n)
		if err != nil {
			return err
		}
		if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (p == path && (attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory) {
			return fmt.Errorf("unexpected path type: %s", p)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !allowed(owner) {
		return errors.New("set the path owner to SYSTEM or Administrators")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("set a protected DACL on the controller path")
	}
	for n := uint32(0); n < uint32(dacl.AceCount); n++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, n, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if !allowed((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
				return errors.New("grant controller path access only to SYSTEM and Administrators")
			}
		default:
			return errors.New("unsupported controller path ACL entry")
		}
	}
	return nil
}
