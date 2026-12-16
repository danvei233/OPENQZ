package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"
)

const dialTimeout = 4 * time.Second

func ValidateGuestMode(mode string) error {
	modes := guestModes()
	if len(modes) == 0 || (mode != "auto" && !slices.Contains(modes, mode)) {
		return fmt.Errorf("transport %q is unavailable on this platform", mode)
	}
	return nil
}

func DialGuest(ctx context.Context, mode string, port uint32) (net.Conn, string, error) {
	if err := ValidateGuestMode(mode); err != nil {
		return nil, "", err
	}
	modes := []string{mode}
	if mode == "auto" {
		modes = guestModes()
	}
	var attempts []error
	for _, candidate := range modes {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		attempt, cancel := context.WithTimeout(ctx, dialTimeout)
		conn, err := dialNative(attempt, candidate, port)
		cancel()
		if err == nil {
			return conn, candidate, nil
		}
		attempts = append(attempts, fmt.Errorf("%s: %w", candidate, err))
	}
	return nil, "", errors.Join(attempts...)
}
