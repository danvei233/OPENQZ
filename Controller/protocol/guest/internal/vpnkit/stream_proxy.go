// Derived from moby/vpnkit, go/pkg/libproxy/stream_proxy.go (Apache-2.0).
package vpnkit

import (
	"errors"
	"io"
	"net"
	"strings"
)

// Conn defines a network connection
type Conn interface {
	net.Conn
	CloseWrite() error
}

// ProxyStream data between client and backend, until both are at EOF or quit is closed.
func ProxyStream(client, backend Conn, quit <-chan struct{}) error {
	event := make(chan error, 2)
	var broker = func(to, from Conn) {
		_, err := io.Copy(to, from)
		if err != nil {
			event <- err
			return
		}
		err = to.CloseWrite()
		if err != nil && (errIsNotConnected(err) || errIsBeingClosed(err)) {
			err = nil
		}
		event <- err
	}

	closeBoth := func() { _ = backend.Close(); _ = client.Close() }
	defer closeBoth()
	go broker(client, backend)
	go broker(backend, client)

	var result error
	for i := 0; i < 2; i++ {
		select {
		case err := <-event:
			result = errors.Join(result, err)
			if err != nil {
				closeBoth()
			}
		case <-quit:
			// Interrupt the two brokers and "join" them.
			closeBoth()
			for ; i < 2; i++ {
				<-event
			}
			return nil
		}
	}
	return result
}

func errIsNotConnected(err error) bool {
	return strings.HasSuffix(err.Error(), "is not connected")
}

func errIsBeingClosed(err error) bool {
	return strings.HasSuffix(err.Error(), "is being closed.")
}
