package runtime

import (
	"context"
	"encoding/json"
	"io"

	"openqz/controller/internal/bundle"
	"openqz/controller/sdk"
)

// Image identifies both the archive approved by the host and the executable
// the sandbox must verify when starting the process.
type Image struct {
	Executable, ExecutableSHA256, ArchiveSHA256 string
}

type LaunchRequest struct {
	Package, DataDir string
	Image            Image
	Stderr           io.Writer
}

type HostCallback func(context.Context, string, json.RawMessage) (any, error)

// Prepare verifies and extracts the bundle without running code. The manager
// checks restore approval against that image before calling Launch.
type Launcher interface {
	Prepare(bundle.Archive, string, bundle.Contracts) (Image, error)
	Launch(context.Context, LaunchRequest, HostCallback) (Process, sdk.Manifest, error)
}

// Process owns the RPC connection and the child; Close releases both, Wait
// observes process exit. A failed Launch releases them before returning.
type Process interface {
	HTTP(context.Context, sdk.Request) (sdk.Response, error)
	Call(context.Context, string, json.RawMessage) (json.RawMessage, error)
	io.Closer
	Wait() error
}
