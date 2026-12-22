//go:build !windows

package updater

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

const enforcePermissions = true

func runService(run func(context.Context) error) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return run(ctx)
}
