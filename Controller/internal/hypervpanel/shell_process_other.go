//go:build !windows

package hypervpanel

import "os/exec"

type shellProcessTree struct{}

func startShellProcess(command *exec.Cmd) (*shellProcessTree, error) {
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &shellProcessTree{}, nil
}

func (tree *shellProcessTree) stop(command *exec.Cmd) {
	if command.Process != nil {
		_ = command.Process.Kill()
	}
}

func (tree *shellProcessTree) close() {
}
