package rescue

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strconv"
	"syscall"
)

const (
	wsaIPPktinfo    = 19
	wsaSizeT        = strconv.IntSize / 8
	wsaCmsgHeader   = wsaSizeT + 8
	wsaInPktinfoLen = 8
)

func enableUDPPacketInfo(sock *net.UDPConn) error {
	raw, err := sock.SyscallConn()
	if err != nil {
		return err
	}
	var optErr error
	if err = raw.Control(func(fd uintptr) {
		optErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, wsaIPPktinfo, 1)
	}); err != nil {
		return err
	}
	return optErr
}

// This socket requests only IP_PKTINFO. Its WSACMSGHDR precedes IN_PKTINFO.
func readUDPPacketInfo(control []byte) (netip.Addr, uint32) {
	if len(control) < wsaCmsgHeader+wsaInPktinfoLen {
		return netip.Addr{}, 0
	}
	var n uint64
	if wsaSizeT == 8 {
		n = binary.NativeEndian.Uint64(control[:wsaSizeT])
	} else {
		n = uint64(binary.NativeEndian.Uint32(control[:wsaSizeT]))
	}
	if n != wsaCmsgHeader+wsaInPktinfoLen ||
		binary.NativeEndian.Uint32(control[wsaSizeT:]) != syscall.IPPROTO_IP ||
		binary.NativeEndian.Uint32(control[wsaSizeT+4:]) != wsaIPPktinfo {
		return netip.Addr{}, 0
	}
	info := control[wsaCmsgHeader:]
	return netip.AddrFrom4([4]byte(info[:4])), binary.NativeEndian.Uint32(info[4:8])
}

func writeUDPPacketInfo(local netip.Addr, ifIndex uint32) []byte {
	b := make([]byte, wsaCmsgHeader+wsaInPktinfoLen)
	if wsaSizeT == 8 {
		binary.NativeEndian.PutUint64(b[:wsaSizeT], uint64(len(b)))
	} else {
		binary.NativeEndian.PutUint32(b[:wsaSizeT], uint32(len(b)))
	}
	binary.NativeEndian.PutUint32(b[wsaSizeT:], syscall.IPPROTO_IP)
	binary.NativeEndian.PutUint32(b[wsaSizeT+4:], wsaIPPktinfo)
	info := b[wsaCmsgHeader:]
	ip := local.As4()
	copy(info[:4], ip[:])
	binary.NativeEndian.PutUint32(info[4:], ifIndex)
	return b
}
