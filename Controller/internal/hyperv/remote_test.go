package hyperv

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestVMConnectIsolation(t *testing.T) {
	hello := []byte{3, 0, 0, 19, 14, 224, 0, 0, 0, 0, 0, 1, 0, 8, 0, 1, 0, 0, 0}
	for _, data := range [][]byte{hello, preconnection("00000000-0000-4000-8000-000000000001"), append(append([]byte{}, hello[:15]...), 2, 0, 0, 0)} {
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(time.Second))
		b.SetDeadline(time.Now().Add(time.Second))
		done := make(chan bool, 1)
		go func() { defer a.Close(); done <- acceptConsoleHello(a) }()
		for _, v := range data {
			if _, e := b.Write([]byte{v}); e != nil {
				break
			}
		}
		var reply [19]byte
		_, e := io.ReadFull(b, reply[:])
		b.Close()
		valid := bytes.Equal(data, hello)
		if <-done != valid || (e == nil) != valid {
			t.Fatal("unexpected result for console negotiation")
		}
	}
}
