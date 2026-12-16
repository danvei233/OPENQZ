//go:build linux || windows

package rescue

import (
	"net"
	"net/netip"
	"runtime"
	"testing"
	"time"
)

func TestWildcardUDPRepliesFromRequestedAddress(t *testing.T) {
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, c := range []*net.UDPConn{sock, client} {
		if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := enableUDPPacketInfo(sock); err != nil {
		t.Fatal(err)
	}
	listener := udpListener{UDPConn: sock, wildcard: true, report: func(err error) { t.Fatal(err) }}
	port := uint16(sock.LocalAddr().(*net.UDPAddr).Port)
	var buf [64]byte
	addresses := []string{"127.0.0.1"}
	if runtime.GOOS == "linux" {
		addresses = append(addresses, "127.0.0.2")
	} else {
		// Winsock requires IP_PKTINFO's source address to be explicitly assigned.
		ifAddrs, err := net.InterfaceAddrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, addr := range ifAddrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err == nil && prefix.Addr().Is4() && prefix.Addr().IsGlobalUnicast() {
				addresses = append(addresses, prefix.Addr().String())
				break
			}
		}
	}
	for _, ip := range addresses {
		destination := netip.AddrPortFrom(netip.MustParseAddr(ip), port)
		if _, err := client.WriteToUDPAddrPort([]byte(ip), destination); err != nil {
			t.Fatal(err)
		}
		n, peer, err := listener.ReadPacket(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if peer.LocalIP != destination.Addr() || peer.IfIndex == 0 {
			t.Fatalf("UDP to %s reported destination %s on interface %d", destination, peer.LocalIP, peer.IfIndex)
		}
		if _, err := listener.WritePacket(buf[:n], peer); err != nil {
			t.Fatalf("reply from %s on interface %d: %v", peer.LocalIP, peer.IfIndex, err)
		}
		n, from, err := client.ReadFromUDPAddrPort(buf[:])
		if err != nil || from != destination || string(buf[:n]) != ip {
			t.Fatalf("UDP to %s got %q from %s: %v", destination, buf[:n], from, err)
		}
	}
}
