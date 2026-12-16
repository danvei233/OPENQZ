package guestservice

import (
	"errors"
	"net"

	"github.com/Microsoft/go-winio"
	"github.com/Microsoft/go-winio/pkg/guid"
)

func normalizePeer(value string) (string, error) {
	id, err := guid.FromString(value)
	if err != nil || id == (guid.GUID{}) {
		return "", errors.New("peer must be the Hyper-V VM's GUID")
	}
	return id.String(), nil
}

func listenNative(port uint32) (net.Listener, error) {
	return winio.ListenHvsock(&winio.HvsockAddr{
		VMID: winio.HvsockGUIDChildren(), ServiceID: winio.VsockServiceID(port),
	})
}

func nativePeer(a net.Addr) string {
	if addr, ok := a.(*winio.HvsockAddr); ok {
		return addr.VMID.String()
	}
	return ""
}
