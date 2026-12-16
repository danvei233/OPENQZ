module openqz/guest

go 1.26.0

require (
	github.com/FuturFusion/vsock v0.0.0-20261201175325-a166bb09b7cb
	github.com/Microsoft/go-winio v0.6.4
	github.com/creack/pty v1.1.24
	github.com/kardianos/service v1.3.0
	github.com/mdlayher/vsock v1.4.0
	github.com/pelletier/go-toml/v2 v2.2.4
	golang.org/x/sys v0.49.0
	google.golang.org/protobuf v1.36.11
	openqz/guest-protocol v0.0.0
)

require (
	github.com/mdlayher/socket v0.8.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
)

replace openqz/guest-protocol => ../protocol/guest
