package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/gin-gonic/gin"

	"openqz/controller/internal/bootstrap"
	"openqz/update/updater"
)

var version = "dev"

// This process owns exactly one runtime. Capture standard library, slog and
// Gin diagnostics alongside the runtime's own bounded journals.
func routeDiagnostics(out io.Writer) func() {
	oldLog, oldOut, oldErr := log.Writer(), gin.DefaultWriter, gin.DefaultErrorWriter
	log.SetOutput(out)
	gin.DefaultWriter, gin.DefaultErrorWriter = out, out
	return func() {
		log.SetOutput(oldLog)
		gin.DefaultWriter, gin.DefaultErrorWriter = oldOut, oldErr
	}
}

func main() {
	// Contract validation builds temporary Gin routers; keep stdout as JSON.
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = os.Stderr
	gin.DefaultErrorWriter = os.Stderr
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, errRestart) {
			os.Exit(updater.RestartCode)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		_, err := fmt.Fprintln(stdout, version)
		return err
	}
	flags := flag.NewFlagSet("openqz-controller", flag.ContinueOnError)
	flags.SetOutput(stderr)
	home := flags.String("home", "", "isolated controller runtime directory")
	guestConfig := flags.String("guest-config", "", "native GuestService configuration for run")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: openqz-controller -home <runtime-directory> status")
		fmt.Fprintln(stderr, "       openqz-controller -home <runtime-directory> -guest-config <path> run")
		fmt.Fprintln(stderr, "       openqz-controller hyperv -home <state> -config <path> call|watch|stream")
		fmt.Fprintln(stderr, "       openqz-controller managed -home <state> -master <https-origin> pair")
		fmt.Fprintln(stderr, "       openqz-controller rescue-forward -config <path> -instance <id> -guest-port <port> [-host-port <port>]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 && (flags.Arg(0) == "hyperv" || flags.Arg(0) == "guest-service" || flags.Arg(0) == "rescue-forward" || flags.Arg(0) == "managed") {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if flags.Arg(0) == "hyperv" {
			return runHyperV(ctx, flags.Args()[1:], os.Stdin, stdout, stderr)
		}
		if flags.Arg(0) == "managed" {
			return runManaged(ctx, flags.Args()[1:], stdout, stderr)
		}
		if flags.Arg(0) == "rescue-forward" {
			return runRescueForward(ctx, flags.Args()[1:], stdout, stderr)
		}
		return runGuestService(ctx, flags.Args()[1:], stdout, stderr)
	}
	if *home == "" || flags.NArg() != 1 || (flags.Arg(0) != "status" && flags.Arg(0) != "run") {
		flags.Usage()
		return errors.New("provide -home and a runtime command")
	}
	if (flags.Arg(0) == "run") != (*guestConfig != "") {
		return errors.New("run requires -guest-config; status inspects discovery only")
	}
	manager, store, err := bootstrap.Open(*home)
	if err != nil {
		return err
	}
	defer store.Close()
	defer manager.Close()

	if flags.Arg(0) == "run" {
		defer routeDiagnostics(manager.Log.Diagnostics())()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		done, err := bootstrap.StartGuestService(ctx, manager, *guestConfig)
		if err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, manager.Cancel)
		defer stop()
		stopped := make(chan error, 1)
		go func() {
			err := <-done
			manager.Cancel()
			stopped <- err
		}()
		manager.Restore()
		err = <-stopped
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{
		"component": "openqz-controller", "stage": "foundation",
		"contracts": manager.Contracts(), "plugins": manager.Catalog(), "functions": manager.Functions(),
	})
}
