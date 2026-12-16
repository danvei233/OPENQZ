package supervisor

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReleaseValidationAndPersistence(t *testing.T) {
	base, workspace := t.TempDir(), t.TempDir()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "release.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ca", "cert", "key"} {
		if err := os.WriteFile(filepath.Join(base, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	conf := `control_port=47123
peer_ca="ca"
certificate="cert"
private_key="key"
release_public_key="release.pem"
file_root=` + filepathString(workspace)
	cfg := filepath.Join(base, "guest.toml")
	if err := os.WriteFile(cfg, []byte(conf), 0600); err != nil {
		t.Fatal(err)
	}
	p := &Program{ConfigPath: cfg, StateDir: base}
	artifact := []byte("signed release bytes")
	digest := sha256.Sum256(artifact)
	build := func(version string, body []byte) Intent {
		m, err := json.Marshal(Release{Version: version, Generation: 2, OS: runtime.GOOS, Arch: runtime.GOARCH,
			SHA256: hex.EncodeToString(digest[:]), Size: int64(len(body))})
		if err != nil {
			t.Fatal(err)
		}
		return Intent{Action: "update", Artifact: "candidate", Manifest: m, Signature: ed25519.Sign(priv, m)}
	}
	if err := os.WriteFile(filepath.Join(workspace, "candidate"), artifact, 0600); err != nil {
		t.Fatal(err)
	}
	bad := build("bad-signature", artifact)
	bad.Signature[0] ^= 1
	if err := Request(base, pub, bad); err == nil {
		t.Fatal("bad signature accepted")
	}
	bad = build("bad-digest", artifact)
	if err := Request(base, pub, bad); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "candidate"), []byte(strings.Repeat("x", len(artifact))), 0600); err != nil {
		t.Fatal(err)
	}
	state := State{}
	if _, restart, err := p.handleIntent(&state); restart || err == nil {
		t.Fatalf("bad artifact caused a restart or lacked an error: %t %v", restart, err)
	}
	if s, err := ReleaseStatus(base, ReleaseID(bad.Manifest)); err != nil || s.Outcome != "rejected" || !strings.Contains(s.Error, "SHA-256") {
		t.Fatalf("bad digest result: %+v %v", s, err)
	}
	good := build("valid", artifact)
	if err := os.WriteFile(filepath.Join(workspace, "candidate"), artifact, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Request(base, pub, good); err != nil {
		t.Fatal(err)
	}
	if next, restart, err := p.handleIntent(&state); err != nil || !restart || next.Slot != "a" || next.Generation != 2 {
		t.Fatalf("valid release not staged: %+v %t %v", next, restart, err)
	}
	if s, err := ReadState(base); err != nil || s.Generation != 0 || s.Attempt.Outcome != "testing" {
		t.Fatalf("trial replaced the active generation: %+v %v", s, err)
	}
	if err := Request(base, pub, Intent{Action: "restart"}); err == nil {
		t.Fatal("accepted a restart during the candidate health trial")
	}
	if err := writeJSON(base, "state.json", State{Generation: 2, Slot: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := Request(base, pub, good); err == nil {
		t.Fatal("accepted an old generation")
	}
}

func filepathString(path string) string {
	data, _ := json.Marshal(path)
	return string(data)
}

func TestReleaseHealthNeedsContinuousAuthenticatedPulses(t *testing.T) {
	start := time.Now()
	var h healthPulses
	for _, at := range []time.Duration{0, 10, 20, 31} {
		if h.observe(start.Add(at*time.Second), start) {
			t.Fatal("one stale heartbeat passed the trial")
		}
	}
	h = healthPulses{}
	for _, at := range []time.Duration{0, 10, 35, 45} {
		pulse := start.Add(at * time.Second)
		if h.observe(pulse, pulse) {
			t.Fatal("discontinuous heartbeats passed the trial")
		}
	}
	pulse := start.Add(55 * time.Second)
	if !h.observe(pulse, pulse) {
		t.Fatal("stable authenticated heartbeats did not pass")
	}
}
