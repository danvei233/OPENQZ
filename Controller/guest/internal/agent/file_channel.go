package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"openqz/guest-protocol/session"
	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest/internal/config"
	"openqz/guest/internal/operations"
	"openqz/guest/internal/transport"
)

func runFileChannel(ctx context.Context, cfg config.Config, tlsCfg *tls.Config, info *guestv1.GuestInfo, handler *operations.Handler, offer *guestv1.Welcome) error {
	hello := &guestv1.Hello{ControlSession: offer.GetControlSession(), ChannelTicket: offer.GetFileChannelTicket()}
	handle := func(ctx context.Context, req *guestv1.Request) *guestv1.Response {
		switch req.GetFile().GetOperation().(type) {
		case *guestv1.FileRequest_Upload, *guestv1.FileRequest_UploadStatus, *guestv1.FileRequest_CommitUpload,
			*guestv1.FileRequest_Download, *guestv1.FileRequest_Read, *guestv1.FileRequest_CloseDownload:
			return handler.Handle(ctx, req)
		}
		if req.GetStreamInput().GetKind() == guestv1.StreamData_KIND_FILE {
			return handler.Handle(ctx, req)
		}
		return nil
	}
	var err error
	for range 8 {
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		socket, _, dialErr := transport.DialGuest(ctx, cfg.Transport, cfg.FilePort)
		err = dialErr
		if err != nil {
			continue
		}
		ready := false
		err = session.ClientChannel(ctx, socket, tlsCfg, info, func() { ready = true }, handle, hello)
		if ready {
			return err
		}
	}
	return errors.Join(errors.New("guest file channel handshake failed"), err)
}
