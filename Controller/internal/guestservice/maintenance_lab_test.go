package guestservice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/session"
)

func TestNativeGuestMaintenance(t *testing.T) {
	path := os.Getenv("OPENQZ_GUEST_TEST_MAINTENANCE_CONFIG")
	if path == "" {
		t.Skip("set OPENQZ_GUEST_TEST_MAINTENANCE_CONFIG to run on a lab hypervisor")
	}
	id, err := strconv.ParseInt(os.Getenv("OPENQZ_GUEST_TEST_ID"), 10, 64)
	if err != nil || id <= 0 {
		t.Fatal("provide an explicit OPENQZ_GUEST_TEST_ID")
	}
	seed, err := os.ReadFile(os.Getenv("OPENQZ_GUEST_TEST_RELEASE_SEED"))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("read lab signing seed: %v", err)
	}
	candidate, err := os.ReadFile(os.Getenv("OPENQZ_GUEST_TEST_RELEASE"))
	if err != nil || len(candidate) == 0 {
		t.Fatalf("read lab candidate: %v", err)
	}
	sk := ed25519.NewKeyFromSeed(seed)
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
		t.Fatal("instance missing from lab configuration")
	}
	timeout := 110 * time.Second
	testHealthLoss := os.Getenv("OPENQZ_GUEST_TEST_HEALTH_LOSS") != ""
	if testHealthLoss {
		timeout = 210 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	start := func() func() {
		t.Helper()
		l, err := s.Listen(cfg.ControlPort)
		if err != nil {
			t.Fatal(err)
		}
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- s.Serve(run, l) }()
		return func() {
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	stop := start()
	defer func() { stop() }()
	key := entry.status.Instance
	scope := hostv1.GuestScope{Instance: key, Grant: "lab-maintenance"}
	o := s.Operations(func(_ context.Context, requested hostv1.GuestScope, _ Operation) error {
		if requested != scope {
			return ErrGuestAccess
		}
		return nil
	})
	waitOnline := func() hostv1.GuestStatus {
		t.Helper()
		for {
			out, err := o.GetStatus(ctx, scope)
			if err == nil && out.State == hostv1.GuestOnline && out.Environment != nil {
				return out
			}
			if pause(ctx) != nil {
				t.Fatal("guest failed to go online")
			}
		}
	}
	initial := waitOnline()
	waitFile := func() {
		t.Helper()
		if cfg.FilePort == 0 {
			return
		}
		for {
			s.mu.RLock()
			ready := entry.active != nil && entry.active.fileRPC != nil
			s.mu.RUnlock()
			if ready {
				break
			}
			if pause(ctx) != nil {
				t.Fatal("independent file channel did not connect")
			}
		}
	}
	gen := func() uint64 {
		s.mu.RLock()
		defer s.mu.RUnlock()
		if entry.active == nil {
			return 0
		}
		return entry.status.Generation
	}
	originalGeneration := gen()
	stage := func(version string, generation int, data, expected []byte) hostv1.GuestRelease {
		t.Helper()
		waitFile()
		name := "lab-" + version + ".bin"
		uploadSum := sha256.Sum256(data)
		wantSum := sha256.Sum256(expected)
		transfer := hostv1.GuestFileTransfer{Path: name, Size: uint64(len(data)), Digest: hex.EncodeToString(uploadSum[:])}
		if result, err := o.Upload(ctx, scope, transfer, bytes.NewReader(data)); err != nil || !result.Published {
			t.Fatalf("upload test candidate %s: %+v %v", version, result, err)
		}
		manifest, err := json.Marshal(map[string]any{"version": version, "generation": generation,
			"os": initial.Environment.OS, "arch": initial.Environment.Arch,
			"size": len(expected), "sha256": hex.EncodeToString(wantSum[:])})
		if err != nil {
			t.Fatal(err)
		}
		return hostv1.GuestRelease{Artifact: name, Manifest: manifest, Signature: ed25519.Sign(sk, manifest)}
	}
	do := func(release hostv1.GuestRelease, expected string) hostv1.GuestReleaseStatus {
		t.Helper()
		submitted, err := o.UpdateAgent(ctx, scope, release)
		if err != nil || submitted.Outcome != "scheduled" {
			t.Fatalf("schedule guest update: %+v %v", submitted, err)
		}
		var last string
		for {
			s, err := o.GetUpdateStatus(ctx, scope, submitted.ID)
			if err == nil && s.Outcome != last {
				t.Logf("release %s: %s %s", release.Artifact, s.Outcome, s.Error)
				last = s.Outcome
			}
			if err == nil && (s.Outcome == "installed" || s.Outcome == "rejected" || s.Outcome == "rolled_back") {
				if s.Outcome != expected {
					t.Fatalf("expected %s, got %+v", expected, s)
				}
				return s
			}
			if pause(ctx) != nil {
				t.Fatalf("guest update never reached %s: last=%s result=%+v error=%v", expected, last, s, err)
			}
		}
	}
	corrupt := stage("digest", 1, []byte("bad"), []byte("new"))
	invalid := corrupt
	invalid.Signature = bytes.Clone(corrupt.Signature)
	invalid.Signature[0] ^= 1
	var remote *session.RemoteError
	if _, err := o.UpdateAgent(ctx, scope, invalid); !errors.As(err, &remote) || !strings.Contains(remote.Message, "signature") {
		t.Fatalf("bad signature did not return the original error: %v", err)
	}
	if result := do(corrupt, "rejected"); !strings.Contains(result.Error, "SHA-256") || gen() != originalGeneration {
		t.Fatalf("bad digest affected the live process: %+v", result)
	}
	unbootable := stage("unbootable", 1, []byte("invalid binary"), []byte("invalid binary"))
	if result := do(unbootable, "rolled_back"); result.Error == "" || gen() == originalGeneration {
		t.Fatalf("failed binary did not return to the original agent: %+v", result)
	}
	if got := waitOnline().Environment.AgentVersion; got != initial.Environment.AgentVersion {
		t.Fatalf("rollback reported %s, wanted %s", got, initial.Environment.AgentVersion)
	}
	good := stage("0.1.3-lab-updated", 2, candidate, candidate)
	if result := do(good, "installed"); result.Version != "0.1.3-lab-updated" ||
		waitOnline().Environment.AgentVersion != result.Version {
		t.Fatalf("installed candidate version mismatch: %+v", result)
	}
	if _, err := o.UpdateAgent(ctx, scope, unbootable); !errors.As(err, &remote) || !strings.Contains(remote.Message, "generation") {
		t.Fatalf("downgrade did not return its failure: %v", err)
	}
	t.Log("invalid signature, invalid digest without restart, invalid executable rollback, signed update and downgrade rejection passed")
	if testHealthLoss {
		before := waitOnline().Generation
		trial := stage("health-loss", 3, candidate, candidate)
		status, err := o.UpdateAgent(ctx, scope, trial)
		if err != nil || status.Outcome != "scheduled" {
			t.Fatalf("schedule interrupted trial: %+v %v", status, err)
		}
		for {
			current := waitOnline()
			result, err := o.GetUpdateStatus(ctx, scope, status.ID)
			if err == nil && result.Outcome == "testing" && current.Generation > before {
				break
			}
			if pause(ctx) != nil {
				t.Fatalf("candidate did not begin its live trial: %+v %v", result, err)
			}
		}
		stop()
		stop = func() {}
		// The network adapter stays connected; withhold only the native host
		// listener beyond the 75-second trial to exercise automatic rollback.
		t.Log("candidate connected; withholding native host heartbeats")
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(80 * time.Second):
		}
		stop = start()
		waitOnline()
		result, err := o.GetUpdateStatus(ctx, scope, status.ID)
		if err != nil || result.Outcome != "rolled_back" || !strings.Contains(result.Error, "health check timed out") {
			t.Fatalf("trial without continuous heartbeats did not roll back: %+v %v", result, err)
		}
		t.Log("loss of authenticated heartbeats rolled back the candidate")
	}
}
