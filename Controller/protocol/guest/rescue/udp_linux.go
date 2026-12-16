package rescue

import (
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"
	"unsafe"
)

func enableUDPPacketInfo(sock *net.UDPConn) error {
	raw, err := sock.SyscallConn()
	if err != nil {
		return err
	}
	var optErr error
	if err = raw.Control(func(fd uintptr) {
		optErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_PKTINFO, 1)
	}); err != nil {
		return err
	}
	return optErr
}

func readUDPPacketInfo(control []byte) (netip.Addr, uint32) {
	messages, _ := syscall.ParseSocketControlMessage(control)
	for _, m := range messages {
		if m.Header.Level == syscall.IPPROTO_IP && m.Header.Type == syscall.IP_PKTINFO && len(m.Data) >= syscall.SizeofInet4Pktinfo {
			return netip.AddrFrom4([4]byte(m.Data[8:12])), binary.NativeEndian.Uint32(m.Data[:4])
		}
	}
	return netip.Addr{}, 0
}

func writeUDPPacketInfo(local netip.Addr, ifIndex uint32) []byte {
	b := make([]byte, syscall.CmsgSpace(syscall.SizeofInet4Pktinfo))
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&b[0]))
	h.Level = syscall.IPPROTO_IP
	h.Type = syscall.IP_PKTINFO
	h.SetLen(syscall.CmsgLen(syscall.SizeofInet4Pktinfo))
	info := b[syscall.CmsgLen(0):]
	binary.NativeEndian.PutUint32(info[:4], ifIndex)
	ip := local.As4()
	copy(info[4:8], ip[:]) // ipi_spec_dst selects the source IPv4 address.
	return b
}
