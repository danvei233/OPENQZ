//go:build !linux && !windows

package rescue

import (
	"errors"
	"net"
	"net/netip"
)

func enableUDPPacketInfo(*net.UDPConn) error {
	return errors.ErrUnsupported
}

func readUDPPacketInfo([]byte) (netip.Addr, uint32) {
	return netip.Addr{}, 0
}

func writeUDPPacketInfo(netip.Addr, uint32) []byte {
	return nil
}
