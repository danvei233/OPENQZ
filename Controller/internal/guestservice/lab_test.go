package guestservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/session"
	guestv1 "openqz/guest-protocol/v1"
)

// Run on the hypervisor with a private lab configuration and a guest opted in
// to exec and terminal. No production instance is selected by default.
func TestNativeGuestOperations(t *testing.T) {
	path := os.Getenv("OPENQZ_GUEST_TEST_CONFIG")
	if path == "" {
		t.Skip("set OPENQZ_GUEST_TEST_CONFIG to run on a lab hypervisor")
	}
	id, err := strconv.ParseInt(os.Getenv("OPENQZ_GUEST_TEST_ID"), 10, 64)
	if err != nil || id <= 0 {
		t.Fatal("provide an explicit OPENQZ_GUEST_TEST_ID")
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	entry := s.byID[hostv1.ID(id)]
	if entry == nil {
		t.Fatal("test instance is absent from the lab configuration")
	}
	listener, err := s.Listen(cfg.ControlPort)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	key := entry.status.Instance
	scope := hostv1.GuestScope{Instance: key, Grant: "lab-run"}
	other := hostv1.GuestScope{Instance: key, Grant: "lab-other"}
	service := s.Operations(func(_ context.Context, requested hostv1.GuestScope, _ Operation) error {
		if requested != scope && requested != other {
			return errors.New("lab authorization rejected")
		}
		return nil
	})
	if _, err := service.Run(ctx, hostv1.GuestScope{Instance: key}, hostv1.GuestCommand{}, nil); !errors.Is(err, ErrGuestAccess) {
		t.Fatalf("empty grant error: %v", err)
	}
	var env *hostv1.GuestEnvironment
	for env == nil {
		for _, item := range s.Snapshot() {
			if item.Instance == key && item.State == hostv1.GuestOnline {
				env = item.Environment
			}
		}
		if err := pause(ctx); err != nil {
			t.Fatalf("native guest never connected: %v", err)
		}
	}
	t.Logf("%s over %s as %s, capabilities=%v", env.OS, env.Transport, env.Privilege, env.Capabilities)

	script, command, expected := `read -r x; printf 'QZ:%s' "$x"; printf 'guest-stderr' >&2; exit 7`, "stty size\n", "37 93"
	var shell string
	if env.OS == "windows" {
		script = `$x=[Console]::ReadLine(); [Console]::Write('QZ:'+$x); [Console]::Error.Write('guest-stderr'); exit 7`
		for _, candidate := range env.Shells {
			if strings.HasSuffix(strings.ToLower(candidate), `\cmd.exe`) {
				shell = candidate
			}
		}
		command, expected = "set /a 1200+43\r", "1243"
	}
	p, err := service.Run(ctx, scope, hostv1.GuestCommand{Mode: hostv1.GuestExecSync, Script: script, WorkingDir: "", Timeout: 8 * time.Second}, strings.NewReader("native-test\n"))
	if err != nil || p.ExitCode == nil || *p.ExitCode != 7 || p.State != "exited" {
		t.Fatalf("sync command: %+v %v", p, err)
	}
	var out, stderr bytes.Buffer
	reply, err := service.ReadOutput(ctx, scope, p.ID, "", &out, &stderr)
	if err != nil || !reply.Complete || out.String() != "QZ:native-test" || stderr.String() != "guest-stderr" {
		t.Fatalf("native output: %+v %v %q %q", reply, err, out.String(), stderr.String())
	}
	var remote *session.RemoteError
	if _, err := service.ReadOutput(ctx, other, p.ID, "", io.Discard, io.Discard); !errors.As(err, &remote) || remote.Code != "not_found" {
		t.Fatalf("cross-grant process access: %v", err)
	}
	sleep := "sleep 60"
	if env.OS == "windows" {
		sleep = "Start-Sleep 60"
	}
	p, err = service.Run(ctx, scope, hostv1.GuestCommand{Mode: hostv1.GuestExecAsync, Script: sleep, Timeout: 800 * time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for p.State == "running" {
		if err := pause(ctx); err != nil {
			t.Fatal(err)
		}
		p, err = service.GetProcess(ctx, scope, p.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if p.State != "timed_out" {
		t.Fatalf("timeout state: %+v", p)
	}
	termCtx, endTerm := context.WithTimeout(ctx, 8*time.Second)
	defer endTerm()
	term, err := service.OpenTerminal(termCtx, scope, hostv1.GuestTerminalOpen{Shell: shell, Size: hostv1.GuestTerminalSize{Rows: 20, Cols: 80}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	stream := term.(*guestTerminal).stream
	if _, err := service.call(ctx, other, OperationTerminal, nil, terminalRequest(&guestv1.TerminalRequest{
		Operation: &guestv1.TerminalRequest_Close{Close: stream},
	})); !errors.As(err, &remote) || remote.Code != "not_found" {
		t.Fatalf("cross-grant terminal access: %v", err)
	}
	if err := term.Resize(termCtx, hostv1.GuestTerminalSize{Rows: 37, Cols: 93}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(term, command); err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	buf := make([]byte, 4096)
	for !strings.Contains(result.String(), expected) {
		n, err := term.Read(buf)
		if err != nil {
			t.Fatal(fmt.Errorf("terminal read: %w", err))
		}
		result.Write(buf[:n])
		if result.Len() > 128*1024 {
			t.Fatal("terminal output exceeded limit before finding expected response")
		}
	}
	if os.Getenv("OPENQZ_GUEST_TEST_FILES") != "" {
		if err := term.Close(); err != nil {
			t.Fatal(err)
		}
		if cfg.FilePort != 0 {
			for {
				s.mu.RLock()
				connected := entry.active != nil && entry.active.fileRPC != nil && entry.active.fileRPC != entry.active.rpc
				s.mu.RUnlock()
				if connected {
					break
				}
				if err := pause(ctx); err != nil {
					t.Fatalf("independent native file channel did not connect: %v", err)
				}
			}
			t.Log("independent native file channel authenticated")
		}
		nativeFileTest(t, ctx, service, scope, other)
	}
}

func nativeFileTest(t *testing.T, ctx context.Context, service *Operations, scope, other hostv1.GuestScope) {
	t.Helper()
	name := fmt.Sprintf("qz-lab-%d.bin", time.Now().UnixNano())
	data := bytes.Repeat([]byte{0x00, 0xff, 0x13, 0x37}, 11000)
	sum := sha256.Sum256(data)
	change := hostv1.GuestFileChange{Path: name, Action: hostv1.GuestFileRemove}
	defer func() { _ = service.ChangeFile(ctx, scope, change) }()
	in := hostv1.GuestFileTransfer{Path: name, Size: uint64(len(data)), Digest: hex.EncodeToString(sum[:])}
	progress, err := service.Upload(ctx, scope, in, bytes.NewReader(data[:dataChunk]))
	if !errors.Is(err, io.EOF) || progress.Offset != dataChunk || progress.ID == "" {
		t.Fatalf("partial upload: %+v %v", progress, err)
	}
	var remote *session.RemoteError
	if _, err := service.StatFile(ctx, scope, name); !errors.As(err, &remote) || remote.Code != "not_found" {
		t.Fatalf("partial upload visible: %v", err)
	}
	if _, err := service.UploadStatus(ctx, other, progress.ID); !errors.As(err, &remote) || remote.Code != "not_found" {
		t.Fatalf("cross-grant upload access: %v", err)
	}
	result, err := service.Upload(ctx, scope, progress, bytes.NewReader(data[progress.Offset:]))
	if err != nil || !result.Published {
		t.Fatalf("resumed upload: %+v %v", result, err)
	}
	var out bytes.Buffer
	downloaded, err := service.Download(ctx, scope, hostv1.GuestFileTransfer{Path: name}, &out)
	if err != nil || !bytes.Equal(out.Bytes(), data) || downloaded.Digest != in.Digest {
		t.Fatalf("download: %+v %v, %d bytes", downloaded, err, out.Len())
	}
	t.Log("file upload, resume, atomic publication, digest and download passed")
}
