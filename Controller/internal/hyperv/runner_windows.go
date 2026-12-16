//go:build windows

package hyperv

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ExclusiveRunner permits recovery against this ledger from one live runner.
func ExclusiveRunner(home string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(filepath.Join(home, "hyperv-runner.lock"))
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(e, windows.ERROR_SHARING_VIOLATION) {
		return nil, errors.New("Hyper-V already has a live runner for this state directory")
	}
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), "hyperv-runner.lock"), nil
}
