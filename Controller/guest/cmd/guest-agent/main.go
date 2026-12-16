package main

import (
	"context"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"openqz/guest/internal/agent"
	"openqz/guest/internal/config"
	"openqz/guest/internal/supervisor"
)

func main() {
	cfgPath := flag.String("config", "guest.toml", "path to guest configuration")
	supervised := flag.Bool("supervised", false, "stop when supervisor closes stdin")
	state := flag.String("supervisor-state", "", "protected supervisor state directory")
	health := flag.String("health-file", "", "supervisor heartbeat path for candidate release")
	flag.Parse()
	cfg, err := config.Load(*cfgPath)
	if err == nil {
		self, lookupErr := os.Executable()
		err = lookupErr
		if err == nil {
			err = cfg.ValidateWorkspace(*cfgPath, self, *state)
		}
	}
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if *supervised {
			go func() {
				_, _ = io.Copy(io.Discard, os.Stdin)
				stop()
			}()
		}
		options := agent.Maintenance{}
		if *supervised && *state != "" {
			options.Directory = *state
			if *health != "" {
				options.Healthy = func() error { return supervisor.MarkHealthy(*health) }
			}
		}
		err = agent.Run(ctx, cfg, options)
	}
	if err != nil {
		slog.Error("guest agent stopped", "error", err)
		os.Exit(1)
	}
}
