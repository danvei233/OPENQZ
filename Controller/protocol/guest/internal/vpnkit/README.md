# VPNKit forwarding core

This package adapts `moby/vpnkit` at commit
`42340d105737658de198210f3fac377ff56c7256`. The source was obtained with Git
from `https://github.com/moby/vpnkit.git`. See [LICENSE](LICENSE) (Apache 2.0).

The upstream files come from `go/pkg/libproxy`: `stream_proxy.go` for TCP
stream copying, `udp_proxy.go` for UDP client tracking and replies, and
`udp_encapsulation.go` for datagrams on a reliable stream. OpenQZ adapts them
to authenticated native VM sockets, adds bounded UDP flow tracking and I/O,
validates frame sizes, preserves empty datagrams, and closes both sides of a
TCP proxy on cancellation. Errors are propagated to the controller's status
output.
