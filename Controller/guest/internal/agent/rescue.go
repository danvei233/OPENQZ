package agent

import (
	"context"
	"crypto/tls"
	"sync"
	"time"

	"openqz/guest-protocol/rescue"
	"openqz/guest/internal/config"
	"openqz/guest/internal/transport"
)

func runRescue(ctx context.Context, cfg config.Config, tlsConfig *tls.Config) {
	allowed := make(map[uint16]bool, len(cfg.RescuePorts))
	for _, port := range cfg.RescuePorts {
		allowed[port] = true
	}
	slots := make(chan struct{}, rescue.MaxChannels)
	// An idle channel is assigned to one host listener until its first flow.
	// Keep enough waiting dials for HTTP, HTTPS and remote access together.
	var workers sync.WaitGroup
	workersCount := min(len(allowed), rescue.MaxChannels)
	if cfg.RescueAllPorts {
		workersCount = rescue.MaxChannels
	}
	for range workersCount {
		workers.Go(func() { rescueLoop(ctx, cfg, tlsConfig, allowed, slots) })
	}
	workers.Wait()
}

func rescueLoop(ctx context.Context, cfg config.Config, tlsConfig *tls.Config, allowed map[uint16]bool, slots chan struct{}) {
	var sessions sync.WaitGroup
	defer sessions.Wait()
	delay := time.Second
	for ctx.Err() == nil {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		native, _, err := transport.DialGuest(ctx, cfg.Transport, cfg.RescuePort)
		if err != nil {
			<-slots
		} else {
			next := make(chan bool, 1)
			sessions.Go(func() {
				defer func() { <-slots }()
				defer close(next)
				_ = rescue.GuestWithPolicy(ctx, native, tlsConfig, func(port uint16) bool {
					return cfg.RescueAllPorts || allowed[port]
				}, func() { next <- true })
			})
			select {
			case <-ctx.Done():
				return
			case attached := <-next:
				if attached {
					delay = time.Second
					continue
				}
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(2*delay, 30*time.Second)
	}
}
