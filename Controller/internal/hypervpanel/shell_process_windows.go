//go:build windows

package hypervpanel

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type shellProcessTree struct {
	mu  sync.Mutex
	job windows.Handle
}

func startShellProcess(command *exec.Cmd) (*shellProcessTree, error) {
	if err := command.Start(); err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, err
	}
	return &shellProcessTree{job: job}, nil
}

func (tree *shellProcessTree) stop(_ *exec.Cmd) {
	tree.mu.Lock()
	defer tree.mu.Unlock()
	if tree.job != 0 {
		_ = windows.TerminateJobObject(tree.job, 1)
		_ = windows.CloseHandle(tree.job)
		tree.job = 0
	}
}

func (tree *shellProcessTree) close() {
	tree.mu.Lock()
	defer tree.mu.Unlock()
	if tree.job != 0 {
		_ = windows.CloseHandle(tree.job)
		tree.job = 0
	}
}
