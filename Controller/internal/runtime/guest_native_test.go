package runtime_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/bundle"
	"openqz/controller/internal/guestservice"
	"openqz/controller/internal/runtime"
	hostv1 "openqz/controller/sdk/host/v1"
)

const fixturePackage = "org.openqz.guestfixture"

func TestNativeGuestPlugin(t *testing.T) {
	config, image := os.Getenv("OPENQZ_GUEST_TEST_CONFIG"), os.Getenv("OPENQZ_GUEST_TEST_PLUGIN")
	if config == "" || image == "" {
		t.Skip("set OPENQZ_GUEST_TEST_CONFIG and OPENQZ_GUEST_TEST_PLUGIN on a lab hypervisor")
	}
	gin.SetMode(gin.ReleaseMode)
	id, err := strconv.ParseInt(os.Getenv("OPENQZ_GUEST_TEST_ID"), 10, 64)
	if err != nil || id <= 0 {
		t.Fatal("provide an explicit OPENQZ_GUEST_TEST_ID")
	}
	cfg, err := guestservice.LoadConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FilePort == 0 {
		t.Fatal("the native integration test needs a dedicated file channel")
	}
	var instance hostv1.InstanceKey
	for _, g := range cfg.Guests {
		if g.ID == hostv1.ID(id) {
			instance = hostv1.InstanceKey{ID: g.ID, ProviderRef: g.ProviderRef}
		}
	}
	if instance.ID == 0 {
		t.Fatal("test VM is absent from the config")
	}
	home := t.TempDir()
	installFixture(t, home, image)
	manager, store, err := bootstrap.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer manager.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	done, err := bootstrap.StartGuestService(ctx, manager, config)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if err := <-done; err != nil && err != context.Canceled {
			t.Error(err)
		}
	}()
	if err := manager.Enable(fixturePackage); err != nil {
		t.Fatalf("enable sandboxed fixture: %v; catalog=%+v", err, manager.Catalog())
	}
	grant := runtime.GuestGrant{
		Package: fixturePackage, Principal: "guest test", Purpose: "integration",
		Scope:   hostv1.GuestScope{Instance: instance, Grant: "fixture"},
		Expires: time.Now().Add(time.Minute),
		Actions: map[guestservice.Operation]bool{
			hostv1.GuestStatusGet: true, hostv1.GuestExecRun: true, hostv1.GuestExecOutput: true,
			hostv1.GuestTerminalAccess: true, hostv1.GuestUploadAccess: true, hostv1.GuestDownloadAccess: true,
			hostv1.GuestFileEdit:     true,
			hostv1.GuestRescueAccess: true,
		},
	}
	call := func(g runtime.GuestGrant, req hostv1.GuestInvocation, out any) error {
		b, err := json.Marshal(req)
		if err != nil {
			return err
		}
		res, err := manager.CallWithGuestGrant(ctx, g, "check", b)
		if err == nil && out != nil {
			err = json.Unmarshal(res, out)
		}
		return err
	}
	must := func(req hostv1.GuestInvocation, out any) {
		t.Helper()
		if err := call(grant, req, out); err != nil {
			t.Fatalf("%s: %v", req.Operation, err)
		}
	}
	poll := func(f func() bool) {
		t.Helper()
		for !f() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	var status hostv1.GuestStatus
	poll(func() bool {
		must(hostv1.GuestInvocation{Operation: hostv1.GuestStatusGet}, &status)
		return status.State == hostv1.GuestOnline
	})
	t.Logf("sandboxed plugin -> host -> %s over %s", status.Environment.OS, status.Environment.Transport)

	command := "printf guest-plugin-ok"
	termLine, expected := "printf 'V%s\\n' 82731\n", "V82731"
	var shell string
	if status.Environment.OS == "windows" {
		command = "[Console]::Write('guest-plugin-ok')"
		termLine, expected = "set /a 82000+731\r", "82731"
		for _, name := range status.Environment.Shells {
			if strings.HasSuffix(strings.ToLower(name), `\cmd.exe`) {
				shell = name
			}
		}
	}
	var p hostv1.GuestProcess
	must(hostv1.GuestInvocation{Operation: hostv1.GuestExecRun, Command: &hostv1.GuestCommand{
		Mode: hostv1.GuestExecSync, Script: command, Timeout: 8 * time.Second,
	}}, &p)
	var output hostv1.GuestOutputBatch
	must(hostv1.GuestInvocation{Operation: hostv1.GuestExecOutput, ProcessID: p.ID}, &output)
	if p.ExitCode == nil || *p.ExitCode != 0 || !output.Complete || string(output.Stdout) != "guest-plugin-ok" {
		t.Fatalf("command: %+v / %+v", p, output)
	}

	open := hostv1.GuestInvocation{
		Operation: hostv1.GuestTerminalOpenOp,
		Terminal:  &hostv1.GuestTerminalOpen{Shell: shell, Size: hostv1.GuestTerminalSize{Rows: 24, Cols: 80}},
	}
	var h hostv1.GuestHandle
	must(open, &h)
	read := hostv1.GuestInvocation{Operation: hostv1.GuestTerminalRead, Handle: h.ID}
	other := grant
	other.Principal = "other operator"
	if err := call(other, read, nil); err == nil || !strings.Contains(err.Error(), "outside this grant") {
		t.Fatalf("terminal exposed across principals: %v", err)
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestTerminalResize, Handle: h.ID, Size: &hostv1.GuestTerminalSize{Rows: 35, Cols: 90}}, nil)
	must(hostv1.GuestInvocation{Operation: hostv1.GuestTerminalWrite, Handle: h.ID, Data: []byte(termLine)}, nil)
	var terminal strings.Builder
	poll(func() bool {
		var chunk hostv1.GuestChunk
		must(read, &chunk)
		terminal.Write(chunk.Data)
		return strings.Contains(terminal.String(), expected)
	})
	must(hostv1.GuestInvocation{Operation: hostv1.GuestTerminalClose, Handle: h.ID}, nil)
	if err := call(grant, read, nil); err == nil {
		t.Fatal("terminal remained accessible after close")
	}

	short := grant
	short.Scope.Grant = "expire-test"
	short.Expires = time.Now().Add(time.Second)
	if err := call(short, open, &h); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(time.Until(short.Expires) + 50*time.Millisecond):
	}
	short.Expires = grant.Expires
	if err := call(short, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalRead, Handle: h.ID}, nil); err == nil {
		t.Fatal("a fresh invocation resurrected an expired terminal")
	}

	body := bytes.Repeat([]byte{0, 1, 2, 0xff, 0x81}, 15_000)
	hash := sha256.Sum256(body)
	transfer := hostv1.GuestFileTransfer{Path: "plugin-integration.bin", Size: uint64(len(body)), Digest: hex.EncodeToString(hash[:])}
	uploadReq := hostv1.GuestInvocation{Operation: hostv1.GuestUploadOpen, Transfer: &transfer}
	var upload hostv1.GuestFileHandle
	// File channel ticket redemption follows the first online heartbeat.
	poll(func() bool {
		err := call(grant, uploadReq, &upload)
		if err != nil && !strings.Contains(err.Error(), "guest file channel is offline") {
			t.Fatal(err)
		}
		return err == nil
	})
	var state hostv1.GuestFileTransfer
	first := hostv1.GuestInvocation{Operation: hostv1.GuestUploadWrite, Handle: upload.ID, Data: body[:hostv1.GuestChunkBytes]}
	must(first, &state)
	if state.Offset != hostv1.GuestChunkBytes || state.Published {
		t.Fatalf("unexpected upload before commit: %+v", state)
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestUploadClose, Handle: upload.ID}, nil)
	statusReq := hostv1.GuestInvocation{Operation: hostv1.GuestUploadStatus, TransferID: state.ID}
	if err := call(other, statusReq, nil); err == nil || !strings.Contains(err.Error(), "guest not_found:") {
		t.Fatalf("foreign upload token or original error: %v", err)
	}
	must(statusReq, &state)
	transfer.ID, transfer.Offset = state.ID, state.Offset
	must(uploadReq, &upload)
	for start := int(transfer.Offset); start < len(body); {
		end := min(start+hostv1.GuestChunkBytes, len(body))
		must(hostv1.GuestInvocation{Operation: hostv1.GuestUploadWrite, Handle: upload.ID, Offset: uint64(start), Data: body[start:end]}, &state)
		start = end
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestUploadCommit, Handle: upload.ID}, &state)
	if !state.Published || state.Digest != transfer.Digest {
		t.Fatalf("missing upload publication: %+v", state)
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestUploadClose, Handle: upload.ID}, nil)

	var download hostv1.GuestFileHandle
	must(hostv1.GuestInvocation{Operation: hostv1.GuestDownloadOpen, Transfer: &hostv1.GuestFileTransfer{Path: transfer.Path}}, &download)
	var got []byte
	for {
		var chunk hostv1.GuestChunk
		must(hostv1.GuestInvocation{Operation: hostv1.GuestDownloadRead, Handle: download.ID, Offset: uint64(len(got))}, &chunk)
		if chunk.Offset != uint64(len(got)) || len(chunk.Data) > hostv1.GuestChunkBytes {
			t.Fatal("invalid download chunk")
		}
		got = append(got, chunk.Data...)
		if chunk.EOF {
			break
		}
	}
	if !bytes.Equal(got, body) {
		t.Fatal("binary download mismatch")
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestDownloadClose, Handle: download.ID}, nil)
	must(hostv1.GuestInvocation{Operation: hostv1.GuestFileEdit,
		Change: &hostv1.GuestFileChange{Action: hostv1.GuestFileRemove, Path: transfer.Path}}, nil)

	must(open, &h)
	if err := manager.Disable(fixturePackage, false); err != nil {
		t.Fatal(err)
	}
	if err := manager.Enable(fixturePackage); err != nil {
		t.Fatal(err)
	}
	if err := call(grant, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalRead, Handle: h.ID}, nil); err == nil {
		t.Fatal("restarted plugin inherited the old plugin process's terminal")
	}
	if os.Getenv("OPENQZ_GUEST_TEST_RDP") != "" {
		testPluginForward(t, must, poll)
	}
}

func testPluginForward(t *testing.T, must func(hostv1.GuestInvocation, any), poll func(func() bool)) {
	t.Helper()
	var f hostv1.GuestForward
	must(hostv1.GuestInvocation{Operation: hostv1.GuestRescueOpen, GuestPort: 3389}, &f)
	poll(func() bool {
		must(hostv1.GuestInvocation{Operation: hostv1.GuestRescueStatus, Handle: f.ID}, &f)
		if f.State == "failed" || f.Error != "" {
			t.Fatalf("native forward startup: %+v", f)
		}
		return f.State == "ready"
	})
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(f.HostPort)))
	conn, err := net.DialTimeout("tcp4", address, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	// RDP negotiation request, offering TLS and CredSSP. No login is sent.
	req, _ := hex.DecodeString("030000130ee000000000000100080003000000")
	if _, err := conn.Write(req); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, 11)
	if _, err := io.ReadFull(conn, resp); err != nil || resp[0] != 3 || resp[5] != 0xd0 {
		t.Fatalf("RDP negotiation did not reach the guest: %x %v", resp, err)
	}
	must(hostv1.GuestInvocation{Operation: hostv1.GuestRescueClose, Handle: f.ID}, nil)
	if conn, err := net.DialTimeout("tcp4", address, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("forward continued listening after close")
	}
	t.Log("VPNKit RDP handshake and explicit close passed")
}

func installFixture(t *testing.T, home, image string) {
	t.Helper()
	manifest, err := os.ReadFile(image + ".manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer executable.Close()
	dir := filepath.Join(home, "plugin")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "guest-fixture.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	for _, e := range []struct {
		name string
		data io.Reader
	}{{"manifest.json", bytes.NewReader(manifest)}, {bundle.Target(), executable}} {
		w, err := archive.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err == nil {
			_, err = io.Copy(w, e.data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
