package guestservice

import (
	"errors"
	"net"
	"strconv"

	"github.com/mdlayher/vsock"
)

func normalizePeer(value string) (string, error) {
	cid, err := strconv.ParseUint(value, 10, 32)
	if err != nil || cid < 3 || cid == uint64(^uint32(0)) {
		return "", errors.New("peer must be the VM's VSOCK CID (3–4294967294)")
	}
	return strconv.FormatUint(cid, 10), nil
}

func listenNative(port uint32) (net.Listener, error) {
	// A Linux host can report VMADDR_CID_ANY as its local CID until the
	// vhost transport loads. Accept on ANY and authenticate the remote CID.
	return vsock.ListenContextID(^uint32(0), port, nil)
}

func nativePeer(a net.Addr) string {
	if addr, ok := a.(*vsock.Addr); ok {
		return strconv.FormatUint(uint64(addr.ContextID), 10)
	}
	return ""
}
