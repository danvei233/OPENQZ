//go:build !windows && !linux

package hypervpanel

import "errors"

func newInteractiveConsole() (interactiveConsole, error) {
	return nil, errors.New("宿主机 PowerShell 需要 Windows ConPTY")
}
