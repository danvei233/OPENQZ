//go:build !windows && !linux

package transport

import (
	"context"
	"errors"
	"net"
)

var errPlatform = errors.New("guest transport requires Linux or Windows")

func guestModes() []string { return nil }
func dialNative(context.Context, string, uint32) (net.Conn, error) {
	return nil, errPlatform
}
func ListenHost(uint32, string) (net.Listener, func(net.Addr) bool, error) {
	return nil, nil, errPlatform
}
