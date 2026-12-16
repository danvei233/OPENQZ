package transport

import (
	"context"
	"errors"
	"net"
	"strconv"

	"github.com/mdlayher/vsock"
)

func guestModes() []string { return []string{"vsock"} }

func dialNative(ctx context.Context, _ string, port uint32) (net.Conn, error) {
	conn, err := vsock.DialContext(ctx, vsock.Host, port, nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func ListenHost(port uint32, guest string) (net.Listener, func(net.Addr) bool, error) {
	id, err := strconv.ParseUint(guest, 10, 32)
	if err != nil || id < 3 || id == 0xffffffff {
		return nil, nil, errors.New("peer must be the guest's assigned VSOCK CID")
	}
	listener, err := vsock.ListenContextID(^uint32(0), port, nil)
	if err != nil {
		return nil, nil, err
	}
	return listener, func(addr net.Addr) bool {
		remote, ok := addr.(*vsock.Addr)
		return ok && remote.ContextID == uint32(id)
	}, nil
}
