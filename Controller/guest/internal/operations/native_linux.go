package operations

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/creack/pty"
	guestv1 "openqz/guest-protocol/v1"
)

func Shells() []string {
	var out []string
	for _, path := range []string{"/bin/sh", "/bin/bash", "/bin/dash", "/bin/zsh"} {
		if f, err := os.Stat(path); err == nil && f.Mode().IsRegular() && f.Mode().Perm()&0111 != 0 {
			out = append(out, path)
		}
	}
	return out
}

func TerminalAvailable() bool {
	_, err := os.Stat("/dev/ptmx")
	return err == nil
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

func openDirectory(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
}

func shellInvocation(path, script string, interactive bool) (string, []string, error) {
	shells := Shells()
	if path == "" && len(shells) > 0 {
		path = shells[0]
	}
	for _, shell := range shells {
		if shell == path {
			if interactive {
				return shell, []string{"-i"}, nil
			}
			return shell, []string{"-c", script}, nil
		}
	}
	return "", nil, errors.New("shell is unavailable or outside the system shell list")
}

type unixProcess struct {
	cmd *exec.Cmd
}

func (p *unixProcess) wait() (int32, error) {
	err := p.cmd.Wait()
	if state := p.cmd.ProcessState; state != nil {
		code := int32(state.ExitCode())
		var exit *exec.ExitError
		if code >= 0 && errors.As(err, &exit) {
			return code, nil
		}
		return code, err
	}
	return -1, err
}

func (p *unixProcess) kill() error {
	err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func startProcess(c command, r *processRecord, input bool) (process, io.WriteCloser, error) {
	cmd := exec.Command(c.path, c.args...)
	cmd.Dir, cmd.Env = c.dir, os.Environ()
	for key, value := range c.env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Stdout = r.writer(guestv1.StreamData_KIND_STDOUT)
	cmd.Stderr = r.writer(guestv1.StreamData_KIND_STDERR)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	var stdin io.WriteCloser
	if input {
		var err error
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return nil, nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		if stdin != nil {
			_ = stdin.Close()
		}
		return nil, nil, err
	}
	return &unixProcess{cmd}, stdin, nil
}

type linuxTerminal struct {
	*unixProcess
	*os.File
}

func (t *linuxTerminal) resize(rows, cols uint16) error {
	return pty.Setsize(t.File, &pty.Winsize{Rows: rows, Cols: cols})
}

func startTerminal(path string, args []string, rows, cols uint16) (terminal, error) {
	cmd := exec.Command(path, args...)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TERM=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	fd, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		return nil, err
	}
	return &linuxTerminal{&unixProcess{cmd}, fd}, nil
}
