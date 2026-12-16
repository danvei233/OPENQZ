package guestservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"openqz/guest-protocol/enrollment"
)

type EnrollmentHandler func(context.Context, string, enrollment.Request) (enrollment.Response, error)

func (s *Service) ServeEnrollment(ctx context.Context, port uint32, handle EnrollmentHandler) error {
	if port == 0 || handle == nil {
		return errors.New("guest enrollment requires a native port and handler")
	}
	listener, err := listenNative(port)
	if err != nil {
		return fmt.Errorf("listen for native guest enrollment: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer func() {
		stop()
		_ = listener.Close()
	}()
	var workers sync.WaitGroup
	slots := make(chan struct{}, 8)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				workers.Wait()
				return nil
			}
			return fmt.Errorf("accept native guest enrollment: %w", err)
		}
		select {
		case slots <- struct{}{}:
			workers.Go(func() {
				defer func() { <-slots }()
				s.serveEnrollment(ctx, conn, handle)
			})
		default:
			_ = conn.Close()
		}
	}
}

func (s *Service) serveEnrollment(ctx context.Context, conn net.Conn, handle EnrollmentHandler) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	request := enrollment.Request{}
	if err := enrollment.Read(conn, &request); err != nil {
		return
	}
	peer := nativePeer(conn.RemoteAddr())
	if peer == "" {
		return
	}
	response, err := handle(ctx, peer, request)
	if err != nil {
		slog.Warn("guest enrollment rejected", "peer", peer, "error", err)
		_ = enrollment.Write(conn, enrollment.Response{Error: err.Error()})
		return
	}
	certificateHash := sha256.Sum256(response.Certificate)
	slog.Info("guest enrollment completed", "peer", peer, "certificate_sha256", hex.EncodeToString(certificateHash[:]))
	_ = enrollment.Write(conn, response)
}
