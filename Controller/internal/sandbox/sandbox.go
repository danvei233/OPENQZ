// Package sandbox runs plugin code with OS-enforced isolation. Its only host
// transport is an inherited pair of pipes; plugin output is never an address.
package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type Config struct {
	ID, Executable, DataDir, SHA256 string
	// Only explicit OPENICE_OPTION_* settings are forwarded.
	Env map[string]string
	// Host-owned log sink. The child may write at most 64 KiB to this sink.
	Stderr io.Writer
}

type Process struct {
	Conn net.Conn
	stop func()
	once sync.Once
	done chan struct{}
	err  error
}

func (p *Process) Close() error { p.once.Do(p.stop); p.Conn.Close(); <-p.done; return nil }
func (p *Process) Wait() error  { <-p.done; return p.err }

var idRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var optRE = regexp.MustCompile(`^OPENICE_OPTION_[A-Z0-9_]{1,64}$`)

// Start requires a host-controlled parent of DataDir. Each plugin receives
// its own directory. Never follow links inside that directory from the host.
func Start(ctx context.Context, c Config) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !idRE.MatchString(c.ID) {
		return nil, errors.New("invalid sandbox ID")
	}
	hash, err := hex.DecodeString(c.SHA256)
	if err != nil || len(hash) != sha256.Size {
		return nil, errors.New("expected executable SHA-256")
	}
	for k, v := range c.Env {
		if !optRE.MatchString(k) || len(v) > 4096 || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("invalid sandbox environment key or value: %s", k)
		}
	}
	for _, path := range []*string{&c.DataDir, &c.Executable} {
		if *path == "" {
			return nil, errors.New("missing sandbox path")
		}
		abs, e := filepath.Abs(*path)
		if e != nil {
			return nil, e
		}
		*path = abs
	}
	if filepath.Dir(c.DataDir) == c.DataDir {
		return nil, errors.New("data directory must be a dedicated subdirectory")
	}
	if err = checkPath(filepath.Dir(c.DataDir), true); err != nil {
		return nil, err
	}
	if err = checkPath(c.Executable, false); err != nil {
		return nil, err
	}
	src, err := os.Open(c.Executable)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("executable must be regular")
	}
	return startPlatform(ctx, c, src, hash)
}

func checkPath(path string, dir bool) error {
	// Reject symlinks (including Windows directory junctions) at each step.
	for p := path; ; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if isLink(st) || (p != path || dir) && !st.IsDir() {
			return fmt.Errorf("unsafe sandbox path: %s", p)
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

func copyVerified(dst io.Writer, src io.Reader, want []byte) error {
	h := sha256.New()
	const max = 256 << 20
	n, err := io.Copy(io.MultiWriter(h, dst), io.LimitReader(src, max+1))
	if err != nil {
		return err
	}
	if n > max {
		return errors.New("plugin executable exceeds 256 MiB")
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), hex.EncodeToString(want)) {
		return errors.New("plugin executable SHA-256 mismatch")
	}
	return nil
}

type childIO struct{ in, out, log, hostIn, hostOut, hostLog *os.File }

func newPipes() (*childIO, error) {
	p := &childIO{}
	var e error
	p.in, p.hostIn, e = os.Pipe()
	if e == nil {
		p.hostOut, p.out, e = os.Pipe()
	}
	if e == nil {
		p.hostLog, p.log, e = os.Pipe()
	}
	if e != nil {
		p.closeAll()
		return nil, e
	}
	return p, nil
}
func (p *childIO) closeChild() {
	for _, f := range []*os.File{p.in, p.out, p.log} {
		if f != nil {
			f.Close()
		}
	}
}
func (p *childIO) closeAll() {
	p.closeChild()
	for _, f := range []*os.File{p.hostIn, p.hostOut, p.hostLog} {
		if f != nil {
			f.Close()
		}
	}
}
func attach(ctx context.Context, c Config, p *childIO, kill func(), wait func() error, cleanup func()) *Process {
	p.closeChild()
	host, bridge := net.Pipe() // provides reliable deadlines even for native Windows anonymous pipes
	proc := &Process{Conn: host, stop: kill, done: make(chan struct{})}
	go func() { io.Copy(p.hostIn, bridge); p.hostIn.Close() }()
	go func() { io.Copy(bridge, p.hostOut); bridge.Close(); p.hostOut.Close() }()
	go func() {
		if c.Stderr != nil {
			io.CopyN(c.Stderr, p.hostLog, 64<<10)
		}
		io.Copy(io.Discard, p.hostLog)
		p.hostLog.Close()
	}()
	go func() { proc.err = wait(); proc.once.Do(kill); cleanup(); close(proc.done) }()
	go func() {
		select {
		case <-ctx.Done():
			proc.Close()
		case <-proc.done:
		}
	}()
	return proc
}
