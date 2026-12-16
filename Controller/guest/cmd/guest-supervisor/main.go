package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/kardianos/service"
	"openqz/guest/internal/supervisor"
)

const name = "openqz-guest-supervisor"

func main() {
	if err := run(); err != nil {
		slog.Error("guest supervisor", "error", err)
		os.Exit(1)
	}
}

func run() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(self)
	agentName := "guest-agent"
	if runtime.GOOS == "windows" {
		agentName += ".exe"
	}
	agentPath := flag.String("agent", filepath.Join(dir, agentName), "path to guest-agent")
	cfgPath := flag.String("config", filepath.Join(dir, "guest.toml"), "path to guest configuration")
	stateDir := flag.String("state-dir", filepath.Join(dir, "supervisor-state"), "protected local state and release slots")
	flag.Parse()
	if flag.NArg() > 1 {
		return errors.New("expected install, uninstall, start, stop, restart, status or run")
	}
	for _, path := range []*string{agentPath, cfgPath, stateDir} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return err
		}
	}
	p := &supervisor.Program{AgentPath: *agentPath, ConfigPath: *cfgPath, StateDir: *stateDir}
	s, err := service.New(p, &service.Config{
		Name:        name,
		DisplayName: "OpenQZ Guest Supervisor",
		Description: "Supervises the OpenQZ GuestAgent service process.",
		Executable:  self,
		Arguments:   []string{"-agent", *agentPath, "-config", *cfgPath, "-state-dir", *stateDir},
		Option:      service.KeyValue{"OnFailure": "restart"},
	})
	if err != nil {
		return err
	}
	switch action := flag.Arg(0); action {
	case "", "run":
		return s.Run()
	case "status":
		status, err := s.Status()
		if err != nil {
			return err
		}
		switch status {
		case service.StatusRunning:
			fmt.Println("running")
		case service.StatusStopped:
			fmt.Println("stopped")
		default:
			fmt.Println("unknown")
		}
		return nil
	case "install", "uninstall", "start", "stop", "restart":
		return service.Control(s, action)
	default:
		return fmt.Errorf("unknown service action %q", action)
	}
}
