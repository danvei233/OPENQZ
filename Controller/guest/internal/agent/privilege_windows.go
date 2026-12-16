package agent

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func servicePrivilege() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	if !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return "", errors.New("start GuestAgent with the LocalSystem service account")
	}
	return "system", nil
}

func systemVersion() (distribution, version string) {
	os := windows.RtlGetVersion()
	if os != nil {
		version = fmt.Sprintf("%d.%d.%d", os.MajorVersion, os.MinorVersion, os.BuildNumber)
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		distribution, _, _ = key.GetStringValue("EditionID")
	}
	return distribution, version
}
