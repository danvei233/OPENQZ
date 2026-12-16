//go:build !windows

package hyperv

import (
	"context"
	"errors"
	"net"
)

func openConsole(context.Context, string) (net.Conn, error) {
	return nil, errors.New("该节点没有 Hyper-V 控制台")
}
