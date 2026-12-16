package vpnkit

import (
	"bytes"
	"testing"
)

func TestDatagramRejectsMalformedLengths(t *testing.T) {
	for _, packet := range [][]byte{
		{10, 0, 255, 255},                     // Invalid encoded IP length.
		{10, 0, 0, 0, 0, 0, 1, 0},             // IPv4 relay does not use a zone.
		{10, 0, 0, 0, 0, 0, 0, 0, 255, 255},   // Payload exceeds the stated frame.
		{12, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1, 2}, // Destination buffer is too small.
	} {
		d := &udpDatagram{payload: make([]byte, 1)}
		if _, err := d.Unmarshal(bytes.NewReader(packet)); err == nil {
			t.Errorf("accepted malformed datagram %x", packet)
		}
	}
}
