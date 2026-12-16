package hypervpanel

import (
	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

type hostConsole struct {
	*conpty.ConPty
	job windows.Handle
}

func (c *hostConsole) Close() error { windows.CloseHandle(c.job); return c.ConPty.Close() }
func newInteractiveConsole() (interactiveConsole, error) {
	path := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	c, e := conpty.Start(windows.ComposeCommandLine([]string{path, "-NoLogo", "-NoProfile"}), conpty.ConPtyDimensions(100, 30))
	if e != nil {
		return nil, e
	}
	j, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		c.Close()
		return nil, e
	}
	l := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	l.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, e = windows.SetInformationJobObject(j, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&l)), uint32(unsafe.Sizeof(l)))
	if e == nil {
		var h windows.Handle
		h, e = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Pid()))
		if e == nil {
			e = windows.AssignProcessToJobObject(j, h)
			windows.CloseHandle(h)
		}
	}
	if e != nil {
		windows.CloseHandle(j)
		c.Close()
		return nil, e
	}
	return &hostConsole{c, j}, nil
}
