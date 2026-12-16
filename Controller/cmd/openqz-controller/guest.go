package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"time"

	"openqz/controller/internal/guestservice"
)

func runGuestService(parent context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("guest-service", flag.ContinueOnError)
	flags.SetOutput(stderr)
	cfgPath := flags.String("config", "", "guest service configuration (JSON)")
	interval := flags.Duration("report-interval", 10*time.Second, "interval between status snapshots")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *cfgPath == "" || *interval < time.Second || flags.NArg() != 0 {
		return errors.New("provide -config and a report interval of at least 1 second")
	}
	cfg, err := guestservice.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	service, err := guestservice.New(cfg)
	if err != nil {
		return err
	}
	listener, err := service.Listen(cfg.ControlPort)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, 1)
	go func() { done <- service.Serve(ctx, listener) }()
	defer func() {
		cancel()
		<-done
	}()
	output := json.NewEncoder(stdout)
	tick := time.NewTicker(*interval)
	defer tick.Stop()
	for {
		if err := output.Encode(service.Snapshot()); err != nil {
			return err
		}
		select {
		case <-tick.C:
		case err := <-done:
			// Preserve the completed result for the deferred join.
			done <- err
			return err
		}
	}
}
