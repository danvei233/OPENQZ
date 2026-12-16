//go:build !linux && !windows

package agent

import "errors"

func servicePrivilege() (string, error) {
	return "", errors.New("GuestAgent requires Linux or Windows")
}

func systemVersion() (string, string) { return "", "" }
