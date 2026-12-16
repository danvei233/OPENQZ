package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"openqz/guest-protocol/session"
	"openqz/guest-protocol/trust"
	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest/internal/transport"
)

func main() {
	if err := run(); err != nil {
		slog.Error("guest host probe stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	port := flag.Uint64("port", 0, "native control port")
	peer := flag.String("peer", "", "expected guest CID (Linux host) or VM ID (Windows host)")
	peerCA := flag.String("peer-ca", "", "CA for the guest certificate")
	cert := flag.String("cert", "", "host certificate (PEM)")
	key := flag.String("key", "", "host private key (PEM)")
	pin := flag.String("peer-sha256", "", "SHA-256 of the guest leaf certificate (DER, hexadecimal)")
	once := flag.Bool("once", false, "complete on the first verified ping")
	timeout := flag.Duration("timeout", time.Minute, "maximum time to wait with -once")
	flag.Parse()
	if *port == 0 || *port >= uint64(^uint32(0)) || *peer == "" {
		return errors.New("set a valid native port and expected guest peer")
	}
	tlsConfig, err := trust.Server(trust.Credentials{
		CA: *peerCA, Certificate: *cert, PrivateKey: *key,
	}, *pin)
	if err != nil {
		return err
	}
	listener, match, err := transport.ListenHost(uint32(*port), *peer)
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	unblock := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer unblock()
	slog.Info("waiting for configured guest", "port", *port)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) || (ctx.Err() == nil && errors.Is(err, net.ErrClosed)) {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if !match(conn.RemoteAddr()) {
			slog.Warn("ignored connection from unexpected VM identity")
			_ = conn.Close()
			continue
		}
		err = session.Probe(ctx, conn, tlsConfig, *once, func(info *guestv1.GuestInfo) {
			slog.Info("guest authenticated and ping verified",
				"version", info.GetAgentVersion(), "os", info.GetOs(), "arch", info.GetArch(),
				"transport", info.GetTransport(), "capabilities", info.GetCapabilities())
		})
		if err == nil && *once {
			return nil
		}
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return ctx.Err()
		}
		slog.Warn("guest session disconnected", "error", err)
	}
}
