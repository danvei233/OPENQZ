// Package pluginprocess connects OPENICE's runtime to the OS sandbox and RPC SDK.
package pluginprocess

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"time"

	"openqz/controller/internal/bundle"
	"openqz/controller/internal/runtime"
	"openqz/controller/internal/sandbox"
	"openqz/controller/sdk"
)

type Launcher struct{}

func (Launcher) Prepare(a bundle.Archive, cache string, contracts bundle.Contracts) (runtime.Image, error) {
	bin, digest, err := a.Extract(cache, contracts)
	if err != nil {
		return runtime.Image{}, err
	}
	// Extract stores the verified image in cache/<sha256 of the open archive>/.
	return runtime.Image{Executable: bin, ExecutableSHA256: digest, ArchiveSHA256: filepath.Base(filepath.Dir(bin))}, nil
}

func (Launcher) Launch(ctx context.Context, req runtime.LaunchRequest, callback runtime.HostCallback) (runtime.Process, sdk.Manifest, error) {
	child, err := sandbox.Start(ctx, sandbox.Config{ID: req.Package, Executable: req.Image.Executable, SHA256: req.Image.ExecutableSHA256, DataDir: req.DataDir, Stderr: req.Stderr})
	if err != nil {
		return nil, sdk.Manifest{}, err
	}
	setup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	peer, err := sdk.Connect(setup, child.Conn)
	if err != nil {
		child.Close()
		return nil, sdk.Manifest{}, err
	}
	proc := &process{Peer: peer, child: child}
	manifest, err := peer.Init(setup, callback)
	if err != nil {
		proc.Close()
		return nil, sdk.Manifest{}, err
	}
	return proc, manifest, nil
}

type process struct {
	sdk.Peer
	child *sandbox.Process
}

func (p *process) Wait() error { return p.child.Wait() }
func (p *process) Close() error {
	var err error
	if conn, ok := p.Peer.(io.Closer); ok {
		err = conn.Close()
	}
	return errors.Join(err, p.child.Close())
}
