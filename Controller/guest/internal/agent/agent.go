package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"runtime"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"openqz/guest-protocol/session"
	"openqz/guest-protocol/trust"
	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest/internal/config"
	"openqz/guest/internal/operations"
	"openqz/guest/internal/supervisor"
	"openqz/guest/internal/transport"
)

var Version = "0.1.4"

type Maintenance struct {
	Directory string
	Healthy   func() error
}

func Run(ctx context.Context, cfg config.Config, maintenance Maintenance) error {
	if err := transport.ValidateGuestMode(cfg.Transport); err != nil {
		return err
	}
	if err := ensureEnrollment(ctx, &cfg); err != nil {
		return err
	}
	info, err := guestInfo()
	if err != nil {
		return err
	}
	info.Shells = operations.Shells()
	if cfg.AllowExec {
		info.Capabilities = append(info.Capabilities, "exec")
	}
	terminalEnabled := cfg.AllowTerminal && operations.TerminalAvailable() && len(info.Shells) != 0
	if terminalEnabled {
		info.Capabilities = append(info.Capabilities, "terminal", "terminal.scope")
	}
	var files *operations.Files
	if cfg.FileRoot != "" {
		files, err = operations.OpenFiles(cfg.FileRoot)
		if err != nil {
			return fmt.Errorf("open guest file workspace: %w", err)
		}
		defer files.Close()
		info.Capabilities = append(info.Capabilities, "file")
		if cfg.FilePort != 0 {
			info.Capabilities = append(info.Capabilities, "file.channel")
		}
	}
	var releaseKey ed25519.PublicKey
	if maintenance.Directory != "" {
		info.Capabilities = append(info.Capabilities, "agent.restart")
		if cfg.ReleaseKey != "" {
			releaseKey, err = supervisor.ReadReleaseKey(cfg.ReleaseKey)
			if err != nil {
				return fmt.Errorf("load guest release trust: %w", err)
			}
			info.Capabilities = append(info.Capabilities, "agent.update")
			info.Capabilities = append(info.Capabilities, "agent.update.status")
		}
	}
	credentials := trust.Credentials{
		CA: cfg.PeerCA, Certificate: cfg.Certificate, PrivateKey: cfg.PrivateKey,
	}
	tlsConfig, err := trust.Client(credentials, cfg.HostName, cfg.HostCertSHA256)
	if err != nil {
		return err
	}
	if cfg.RescuePort != 0 {
		rescueTLS, err := trust.RescueClient(credentials, cfg.HostName, cfg.HostCertSHA256)
		if err != nil {
			return err
		}
		info.Capabilities = append(info.Capabilities, "rescue.tcp", "rescue.udp")
		ctxRescue, cancel := context.WithCancel(ctx)
		var running sync.WaitGroup
		running.Go(func() {
			runRescue(ctxRescue, cfg, rescueTLS)
		})
		defer func() {
			cancel()
			running.Wait()
		}()
	}
	runReconnect(ctx, "guest control", func() (time.Time, error) {
		conn, mode, err := transport.DialGuest(ctx, cfg.Transport, cfg.ControlPort)
		var connectedAt time.Time
		if err == nil {
			info.Transport = mode
			handler := operations.New(ctx, operations.Options{Exec: cfg.AllowExec, Terminal: terminalEnabled, Files: files})
			controlCtx, stop := context.WithCancel(ctx)
			var workers sync.WaitGroup
			handle := func(ctx context.Context, req *guestv1.Request) *guestv1.Response {
				var intent supervisor.Intent
				switch op := req.GetAgent().GetOperation().(type) {
				case *guestv1.AgentRequest_Restart:
					if maintenance.Directory != "" {
						intent.Action = "restart"
					}
				case *guestv1.AgentRequest_Update:
					if releaseKey != nil {
						intent = supervisor.Intent{Action: "update", Artifact: op.Update.GetStagedArtifactId(),
							Manifest: op.Update.GetReleaseManifest(), Signature: op.Update.GetManifestSignature()}
					}
				case *guestv1.AgentRequest_UpdateStatus:
					if releaseKey == nil {
						break
					}
					id := op.UpdateStatus
					raw, err := hex.DecodeString(id)
					if err != nil || len(raw) != 32 {
						return agentFailure("invalid_argument", errors.New("invalid release manifest digest"))
					}
					result, err := supervisor.ReleaseStatus(maintenance.Directory, hex.EncodeToString(raw))
					if errors.Is(err, fs.ErrNotExist) {
						return agentFailure("not_found", errors.New("guest release attempt was not found"))
					}
					if err != nil {
						return agentFailure("maintenance_failed", err)
					}
					return &guestv1.Response{Result: &guestv1.Response_UpdateStatus{UpdateStatus: &guestv1.UpdateStatus{
						Id: result.ID, Version: result.Version, Outcome: result.Outcome, Error: result.Error,
					}}}
				}
				if intent.Action != "" {
					if err := supervisor.Request(maintenance.Directory, releaseKey, intent); err != nil {
						return agentFailure("maintenance_failed", err)
					}
					return &guestv1.Response{Result: &guestv1.Response_Ok{Ok: &guestv1.Empty{}}}
				}
				return handler.Handle(ctx, req)
			}
			err = session.ClientWithHealth(controlCtx, conn, tlsConfig, info, func() {
				connectedAt = time.Now()
				slog.Info("guest control connected", "transport", mode, "protocol", session.Version)
			}, handle, nil, func(w *guestv1.Welcome) {
				if cfg.FilePort == 0 || len(w.GetFileChannelTicket()) != session.SessionIDBytes {
					return
				}
				offer := proto.CloneOf(w)
				workers.Go(func() {
					if err := runFileChannel(controlCtx, cfg, tlsConfig, info, handler, offer); err != nil && controlCtx.Err() == nil {
						slog.Warn("guest file channel unavailable", "error", err)
						_ = conn.Close() // Renew a consumed/expired ticket with a fresh control session.
					}
				})
			}, maintenance.Healthy)
			stop()
			workers.Wait()
			handler.Close()
		}
		return connectedAt, err
	})
	return nil
}

func agentFailure(code string, err error) *guestv1.Response {
	return &guestv1.Response{Result: &guestv1.Response_Error{Error: &guestv1.Error{Code: code, Message: err.Error()}}}
}

func runReconnect(ctx context.Context, component string, connect func() (time.Time, error)) {
	const minRetry = time.Second
	const maxRetry = 30 * time.Second
	delay := minRetry
	for ctx.Err() == nil {
		connectedAt, err := connect()
		if ctx.Err() != nil {
			break
		}
		if !connectedAt.IsZero() && time.Since(connectedAt) >= session.HeartbeatPeriod {
			delay = minRetry
		}
		wait := delay/2 + rand.N(delay/2)
		slog.Warn(component+" unavailable", "error", err, "retry_in", wait)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay = min(delay*2, maxRetry)
	}
}

func guestInfo() (*guestv1.GuestInfo, error) {
	privilege, err := servicePrivilege()
	if err != nil {
		return nil, err
	}
	name, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("read hostname: %w", err)
	}
	distribution, osVersion := systemVersion()
	return &guestv1.GuestInfo{
		AgentVersion:    Version,
		ProtocolVersion: session.Version,
		Os:              runtime.GOOS,
		Distribution:    distribution,
		OsVersion:       osVersion,
		Arch:            runtime.GOARCH,
		Hostname:        name,
		Privilege:       privilege,
		Capabilities:    []string{"agent.ping", "agent.info", "agent.capabilities"},
	}, nil
}
