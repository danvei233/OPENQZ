// Derived from moby/vpnkit, go/pkg/libproxy/udp_encapsulation.go (Apache-2.0).
package vpnkit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
)

// udpEncapsulator encapsulates a UDP connection and listener
type udpEncapsulator struct {
	net.Conn
	r sync.Mutex
	w sync.Mutex
}

// ReadFromUDP reads the bytestream from a udpEncapsulator, returning the
// number of bytes read and the unpacked UDPAddr struct
func (u *udpEncapsulator) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	u.r.Lock()
	defer u.r.Unlock()
	datagram := &udpDatagram{payload: b}
	length, err := datagram.Unmarshal(u.Conn)
	if err != nil {
		return 0, nil, err
	}
	udpAddr := net.UDPAddr{IP: *datagram.IP, Port: int(datagram.Port), Zone: datagram.Zone}
	return length, &udpAddr, nil
}

// WriteToUDP writes a bytestream to a specified UDPAddr, returning the number
// of bytes successfully written
func (u *udpEncapsulator) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	u.w.Lock()
	defer u.w.Unlock()
	datagram := &udpDatagram{payload: b, IP: &addr.IP, Port: uint16(addr.Port), Zone: addr.Zone}
	return len(b), datagram.Marshal(u.Conn)
}

func (u *udpEncapsulator) Read(b []byte) (int, error) {
	n, _, err := u.ReadFromUDP(b)
	return n, err
}

func (u *udpEncapsulator) Write(b []byte) (int, error) {
	return u.WriteToUDP(b, &net.UDPAddr{})
}

// NewUDPConn preserves datagram boundaries on a stream.
func NewUDPConn(conn net.Conn) net.Conn {
	return &udpEncapsulator{Conn: conn}
}

type udpDatagram struct {
	payload []byte
	IP      *net.IP
	Port    uint16
	Zone    string
}

// Marshal marshals data from the udpDatagram to the provided connection
func (u *udpDatagram) Marshal(w io.Writer) error {
	if len(u.payload) > UDPBufSize || len(*u.IP) > net.IPv6len || len(u.Zone) != 0 {
		return errors.New("invalid UDP forwarding frame")
	}
	// marshal the variable length header to a temporary buffer
	var header bytes.Buffer
	length := uint16(len(*u.IP))
	if err := binary.Write(&header, binary.LittleEndian, &length); err != nil {
		return err
	}

	if err := binary.Write(&header, binary.LittleEndian, u.IP); err != nil {
		return err
	}

	if err := binary.Write(&header, binary.LittleEndian, &u.Port); err != nil {
		return err
	}

	length = uint16(len(u.Zone))
	if err := binary.Write(&header, binary.LittleEndian, &length); err != nil {
		return err
	}

	if err := binary.Write(&header, binary.LittleEndian, []byte(u.Zone)); err != nil {
		return err
	}

	length = uint16(len(u.payload))
	if err := binary.Write(&header, binary.LittleEndian, &length); err != nil {
		return err
	}

	length = uint16(2 + header.Len() + len(u.payload))
	if err := binary.Write(w, binary.LittleEndian, &length); err != nil {
		return err
	}
	_, err := io.Copy(w, &header)
	if err != nil {
		return err
	}
	payload := bytes.NewBuffer(u.payload)
	_, err = io.Copy(w, payload)
	if err != nil {
		return err
	}
	return nil
}

// Unmarshal unmarshals data from the connection to the udpDatagram
func (u *udpDatagram) Unmarshal(r io.Reader) (int, error) {
	var length, frame uint16
	// frame length
	if err := binary.Read(r, binary.LittleEndian, &frame); err != nil {
		return 0, err
	}
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return 0, err
	}
	if length != 0 && length != net.IPv4len && length != net.IPv6len {
		return 0, errors.New("invalid IP length in UDP forwarding frame")
	}
	var IP net.IP
	IP = make([]byte, length)
	if err := binary.Read(r, binary.LittleEndian, &IP); err != nil {
		return 0, err
	}
	u.IP = &IP
	if err := binary.Read(r, binary.LittleEndian, &u.Port); err != nil {
		return 0, err
	}
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return 0, err
	}
	if length != 0 {
		return 0, errors.New("invalid zone length in UDP forwarding frame")
	}
	Zone := make([]byte, length)
	if err := binary.Read(r, binary.LittleEndian, &Zone); err != nil {
		return 0, err
	}
	u.Zone = string(Zone)
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return 0, err
	}
	if int(length)+len(IP)+10 != int(frame) || int(length) > len(u.payload) || int(length) > UDPBufSize {
		return 0, errors.New("invalid payload length in UDP forwarding frame")
	}
	_, err := io.ReadFull(r, u.payload[0:length])
	if err != nil {
		return 0, err
	}
	return int(length), nil
}
