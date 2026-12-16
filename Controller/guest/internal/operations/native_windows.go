package operations

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	guestv1 "openqz/guest-protocol/v1"
)

func Shells() []string {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	var out []string
	for _, path := range []string{filepath.Join(system, `WindowsPowerShell\v1.0\powershell.exe`), filepath.Join(system, `cmd.exe`)} {
		if f, err := os.Stat(path); err == nil && f.Mode().IsRegular() {
			out = append(out, path)
		}
	}
	return out
}

func shellInvocation(path, script string, interactive bool) (string, []string, error) {
	shells := Shells()
	if path == "" && len(shells) > 0 {
		path = shells[0]
	}
	for _, shell := range shells {
		if !strings.EqualFold(shell, path) {
			continue
		}
		if strings.EqualFold(filepath.Base(shell), "cmd.exe") {
			if interactive {
				return shell, []string{"/D", "/Q"}, nil
			}
			return "", nil, errors.New("use Windows PowerShell for scripts or run an executable with argv")
		}
		args := []string{"-NoLogo", "-NoProfile"}
		if !interactive {
			args = append(args, "-NonInteractive", "-Command", script)
		}
		return shell, args, nil
	}
	return "", nil, errors.New("shell is unavailable or outside the system shell list")
}

func TerminalAvailable() bool {
	return windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find() == nil
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}

func openDirectory(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}

type winProcess struct {
	mu      sync.Mutex
	job     windows.Handle
	process windows.Handle
	io      sync.WaitGroup
}

func (p *winProcess) kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.job == 0 {
		return nil
	}
	return windows.TerminateJobObject(p.job, 1)
}

func (p *winProcess) wait() (int32, error) {
	result, err := windows.WaitForSingleObject(p.process, windows.INFINITE)
	var exit uint32
	if err == nil && result == windows.WAIT_OBJECT_0 {
		err = windows.GetExitCodeProcess(p.process, &exit)
	} else if err == nil {
		err = fmt.Errorf("unexpected wait result %d", result)
	}
	p.mu.Lock()
	_ = windows.CloseHandle(p.job) // Also closes descendants holding pipes open.
	p.job = 0
	p.mu.Unlock()
	_ = windows.CloseHandle(p.process)
	p.io.Wait()
	if err != nil {
		return -1, err
	}
	return int32(exit), nil
}

func environment(values map[string]string) []uint16 {
	all := make(map[string]string)
	for _, item := range os.Environ() {
		// Windows drive-local entries (e.g. =C:=...) start with '='.
		if item == "" {
			continue
		}
		key, _, _ := strings.Cut(item[1:], "=")
		all[strings.ToUpper(item[:1]+key)] = item
	}
	for key, value := range values {
		all[strings.ToUpper(key)] = key + "=" + value
	}
	env := make([]string, 0, len(all))
	for _, item := range all {
		env = append(env, item)
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	return utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
}

func launch(c command, child [3]windows.Handle, console windows.Handle) (*winProcess, error) {
	path, err := exec.LookPath(c.path)
	if err != nil {
		return nil, err
	}
	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{path}, c.args...)))
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if c.dir != "" {
		dir, err = windows.UTF16PtrFromString(c.dir)
		if err != nil {
			return nil, err
		}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	owned := true
	defer func() {
		if owned {
			_ = windows.CloseHandle(job)
		}
	}()
	limit := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limit.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err != nil {
		return nil, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	start := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED)
	if console == 0 {
		start.Flags = windows.STARTF_USESTDHANDLES
		start.StdInput, start.StdOutput, start.StdErr = child[0], child[1], child[2]
		if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&child[0]), unsafe.Sizeof(child)); err != nil {
			return nil, err
		}
		flags |= windows.CREATE_NO_WINDOW
	} else {
		// This attribute takes the opaque handle value, with no indirection.
		value := *(*unsafe.Pointer)(unsafe.Pointer(&console))
		if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, value, unsafe.Sizeof(console)); err != nil {
			return nil, err
		}
		start.Flags = windows.STARTF_USESTDHANDLES
	}
	var info windows.ProcessInformation
	env := environment(c.env)
	err = windows.CreateProcess(app, line, nil, nil, console == 0, flags, &env[0], dir, &start.StartupInfo, &info)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(info.Thread)
	// Assign before resuming so the child cannot spawn outside the Job.
	err = windows.AssignProcessToJobObject(job, info.Process)
	if err == nil {
		_, err = windows.ResumeThread(info.Thread)
	}
	if err != nil {
		_ = windows.TerminateProcess(info.Process, 1)
		_ = windows.CloseHandle(info.Process)
		return nil, err
	}
	owned = false
	return &winProcess{job: job, process: info.Process}, nil
}

func startProcess(c command, r *processRecord, input bool) (process, io.WriteCloser, error) {
	var child [3]windows.Handle
	var files [3]*os.File
	started := false
	defer func() {
		for _, h := range child {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
		}
		if !started {
			for _, f := range files {
				if f != nil {
					_ = f.Close()
				}
			}
		}
	}()
	for i := range child {
		read, write, err := os.Pipe()
		if err != nil {
			return nil, nil, err
		}
		end, parent := write, read
		if i == 0 {
			end, parent = read, write
		}
		files[i] = parent
		self := windows.CurrentProcess()
		err = windows.DuplicateHandle(self, windows.Handle(end.Fd()), self, &child[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		_ = end.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	p, err := launch(c, child, 0)
	if err != nil {
		return nil, nil, err
	}
	for i, kind := range []guestv1.StreamData_Kind{guestv1.StreamData_KIND_STDOUT, guestv1.StreamData_KIND_STDERR} {
		f := files[i+1]
		p.io.Go(func() {
			defer f.Close()
			_, _ = io.Copy(r.writer(kind), f)
		})
	}
	started = true
	if !input {
		_ = files[0].Close()
		return p, nil, nil
	}
	return p, files[0], nil
}

type winTerminal struct {
	*winProcess
	mu      sync.Mutex
	console windows.Handle
	in, out *os.File
}

func (t *winTerminal) Read(p []byte) (int, error)  { return t.out.Read(p) }
func (t *winTerminal) Write(p []byte) (int, error) { return t.in.Write(p) }

func (t *winTerminal) resize(rows, cols uint16) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.console == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(t.console, windows.Coord{X: int16(cols), Y: int16(rows)})
}

func (t *winTerminal) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.console == 0 {
		return nil
	}
	// Keep the reader running until ClosePseudoConsole has flushed its output.
	_ = t.in.Close()
	windows.ClosePseudoConsole(t.console)
	t.console = 0
	return t.out.Close()
}

func startTerminal(path string, args []string, rows, cols uint16) (terminal, error) {
	hostIn, toConsole, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer hostIn.Close()
	fromConsole, hostOut, err := os.Pipe()
	if err != nil {
		_ = toConsole.Close()
		return nil, err
	}
	defer hostOut.Close()
	t := &winTerminal{in: toConsole, out: fromConsole}
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, windows.Handle(hostIn.Fd()), windows.Handle(hostOut.Fd()), 0, &t.console)
	if err == nil {
		_ = hostIn.Close()
		_ = hostOut.Close()
		t.winProcess, err = launch(command{path: path, args: args}, [3]windows.Handle{}, t.console)
	}
	if err != nil {
		_ = toConsole.Close()
		_ = fromConsole.Close()
		if t.console != 0 {
			windows.ClosePseudoConsole(t.console)
		}
		return nil, err
	}
	return t, nil
}
