package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"openqz/controller/internal/guestservice"
	hostv1 "openqz/controller/sdk/host/v1"
)

func runRescueForward(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("rescue-forward", flag.ContinueOnError)
	flags.SetOutput(stderr)
	config := flags.String("config", "", "guest service configuration (JSON)")
	instance := flags.Int64("instance", 0, "OpenQZ ID of the guest")
	port := flags.Uint("guest-port", 0, "allowed TCP/UDP port in the guest")
	hostPort := flags.Uint("host-port", 0, "TCP/UDP port on the host (0 chooses a free port)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *config == "" || *instance <= 0 || *port == 0 || *port > 65535 || flags.NArg() != 0 {
		return errors.New("provide -config, a positive -instance and -guest-port between 1 and 65535")
	}
	if *hostPort > 65535 {
		return errors.New("host-port must be between 0 and 65535")
	}
	cfg, err := guestservice.LoadConfig(*config)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	return guestservice.RescueForward(ctx, cfg, hostv1.ID(*instance), uint16(*port), uint16(*hostPort), func(event guestservice.RescueEvent) {
		if event.Error != "" {
			_ = json.NewEncoder(stderr).Encode(event)
		} else {
			_ = encoder.Encode(event)
		}
	})
}
