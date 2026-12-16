package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForwardingScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guest.toml")
	for _, tc := range []struct {
		scope string
		valid bool
	}{
		{"rescue_ports=[22,443]", true},
		{"rescue_all_ports=true", true},
		{"rescue_all_ports=true\nrescue_ports=[22]", false},
		{"rescue_all_ports=false", false},
	} {
		if err := os.WriteFile(path, []byte("control_port=48123\nenrollment_port=48126\nrescue_port=48124\n"+tc.scope), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); (err == nil) != tc.valid {
			t.Fatalf("scope %q: %v", tc.scope, err)
		}
	}
}

func TestGuestWorkspaceProtectsSigningKeyAndState(t *testing.T) {
	base := t.TempDir()
	files, state := filepath.Join(base, "files"), filepath.Join(base, "state")
	for _, dir := range []string{files, state} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(base, "signer.pem")
	if err := os.WriteFile(key, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := (Config{FileRoot: files, ReleaseKey: key}).ValidateWorkspace(state); err != nil {
		t.Fatal(err)
	}
	if err := (Config{FileRoot: base, ReleaseKey: key}).ValidateWorkspace(); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("workspace covering release key: %v", err)
	}
	if err := (Config{FileRoot: base}).ValidateWorkspace(state); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("workspace covering state: %v", err)
	}
}

func TestEnrollmentAllowsGeneratedCredentialsAndRejectsPartialCredentials(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "guest.toml")
	if err := os.WriteFile(path, []byte("control_port = 47123\nenrollment_port = 47126\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PeerCA != filepath.Join(directory, "guest-identity", "ca.pem") ||
		cfg.Certificate != filepath.Join(directory, "guest-identity", "certificate.pem") ||
		cfg.PrivateKey != filepath.Join(directory, "guest-identity", "private-key.pem") {
		t.Fatalf("unexpected generated credential paths: %+v", cfg)
	}
	if err := cfg.ValidateWorkspace(path); err != nil {
		t.Fatalf("workspace protection rejected first enrollment: %v", err)
	}

	if err := os.WriteFile(path, []byte("control_port = 47123\nenrollment_port = 47126\npeer_ca = 'ca.pem'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "all Guest credentials") {
		t.Fatalf("partial credentials should be rejected: %v", err)
	}
}
