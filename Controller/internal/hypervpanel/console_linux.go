package hypervpanel

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
)

type linuxConsole struct {
	*os.File
	process *os.Process
}

func newInteractiveConsole() (interactiveConsole, error) {
	cmd := exec.Command("/bin/bash", "--login")
	cmd.Dir = "/root"
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "HOME=/root")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 100})
	if err != nil {
		return nil, err
	}
	go cmd.Wait()
	return &linuxConsole{f, cmd.Process}, nil
}
func (c *linuxConsole) Resize(w, h int) error {
	return pty.Setsize(c.File, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
}
func (c *linuxConsole) Close() error {
	_ = c.process.Signal(syscall.SIGHUP)
	return c.File.Close()
}
