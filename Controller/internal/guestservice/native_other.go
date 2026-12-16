//go:build !linux && !windows

package guestservice

import (
	"errors"
	"net"
)

var errNative = errors.New("guest listener requires a Linux or Windows host")

func normalizePeer(string) (string, error)      { return "", errNative }
func listenNative(uint32) (net.Listener, error) { return nil, errNative }
func nativePeer(net.Addr) string                { return "" }
