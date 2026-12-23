package updater

import (
	"context"
	"golang.org/x/sys/windows/svc"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

const enforcePermissions = false

type service struct {
	run func(context.Context) error
	err error
}

func (h *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case h.err = <-done:
			if h.err != nil {
				return false, 1
			}
			return false, 0
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 25000}
				cancel()
			}
		}
	}
}

func runService(run func(context.Context) error) error {
	// NSSM starts an ordinary process and must retain its configured working
	// directory. Direct SCM invocation has services.exe as its parent.
	native, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if native {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err = os.Chdir(filepath.Dir(exe)); err != nil {
			return err
		}
		h := &service{run: run}
		name := strings.TrimSpace(os.Getenv("OPENQZ_SERVICE_NAME"))
		if name == "" {
			name = "OpenQZ"
		}
		if err = svc.Run(name, h); err != nil {
			return err
		}
		return h.err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	return run(ctx)
}
