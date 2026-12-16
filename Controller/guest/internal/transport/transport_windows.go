package transport

import (
	"context"
	"errors"
	"net"

	virtio "github.com/FuturFusion/vsock"
	"github.com/Microsoft/go-winio"
	"github.com/Microsoft/go-winio/pkg/guid"
)

func guestModes() []string { return []string{"hyperv", "vsock"} }

func dialNative(ctx context.Context, mode string, port uint32) (net.Conn, error) {
	if mode == "hyperv" {
		conn, err := winio.Dial(ctx, &winio.HvsockAddr{
			VMID: winio.HvsockGUIDParent(), ServiceID: winio.VsockServiceID(port),
		})
		if err != nil {
			return nil, err
		}
		return conn, nil
	}
	conn, err := virtio.DialContext(ctx, virtio.Host, port, nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func ListenHost(port uint32, guest string) (net.Listener, func(net.Addr) bool, error) {
	id, err := guid.FromString(guest)
	if err != nil || id == (guid.GUID{}) {
		return nil, nil, errors.New("peer must be the Hyper-V VM ID")
	}
	listener, err := winio.ListenHvsock(&winio.HvsockAddr{
		VMID: winio.HvsockGUIDChildren(), ServiceID: winio.VsockServiceID(port),
	})
	if err != nil {
		return nil, nil, err
	}
	return listener, func(addr net.Addr) bool {
		remote, ok := addr.(*winio.HvsockAddr)
		return ok && remote.VMID == id
	}, nil
}
