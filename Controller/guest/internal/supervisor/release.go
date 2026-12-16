package supervisor

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const MaxArtifact = 128 << 20

type Release struct {
	Version    string `json:"version"`
	Generation uint64 `json:"generation"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
}

func ReadReleaseKey(path string) (ed25519.PublicKey, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(body)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected a PEM Ed25519 release public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	if pub, ok := key.(ed25519.PublicKey); ok {
		return pub, nil
	}
	return nil, errors.New("release key must be Ed25519")
}

func VerifyRelease(key ed25519.PublicKey, manifest, signature []byte) (Release, error) {
	var release Release
	if len(key) != ed25519.PublicKeySize || len(manifest) == 0 || len(manifest) > 4096 || !ed25519.Verify(key, manifest, signature) {
		return release, errors.New("invalid guest release signature")
	}
	dec := json.NewDecoder(bytes.NewReader(manifest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&release); err != nil {
		return release, fmt.Errorf("invalid guest release manifest: %w", err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return release, errors.New("trailing guest release manifest data")
	}
	digest, err := hex.DecodeString(release.SHA256)
	if release.Version == "" || len(release.Version) > 64 || release.Generation == 0 ||
		release.OS != runtime.GOOS || release.Arch != runtime.GOARCH || release.Size <= 0 || release.Size > MaxArtifact || err != nil || len(digest) != sha256.Size {
		return release, errors.New("guest release version, platform, size or checksum is invalid")
	}
	return release, nil
}

type Intent struct {
	Action    string `json:"action"`
	Artifact  string `json:"artifact,omitempty"`
	Manifest  []byte `json:"manifest,omitempty"`
	Signature []byte `json:"signature,omitempty"`
}

type State struct {
	Slot       string   `json:"slot,omitempty"`
	Generation uint64   `json:"generation,omitempty"`
	Version    string   `json:"version,omitempty"`
	Attempt    *Attempt `json:"attempt,omitempty"`
}

type Attempt struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

func ReleaseID(manifest []byte) string {
	hash := sha256.Sum256(manifest)
	return hex.EncodeToString(hash[:])
}

func ReleaseStatus(dir, id string) (Attempt, error) {
	state, err := ReadState(dir)
	if err != nil {
		return Attempt{}, err
	}
	if state.Attempt != nil && state.Attempt.ID == id {
		return *state.Attempt, nil
	}
	body, err := os.ReadFile(filepath.Join(dir, "intent.json"))
	if errors.Is(err, fs.ErrNotExist) {
		// The supervisor publishes the outcome before removing the intent.
		state, err = ReadState(dir)
		if err != nil {
			return Attempt{}, err
		}
		if state.Attempt != nil && state.Attempt.ID == id {
			return *state.Attempt, nil
		}
		return Attempt{}, fs.ErrNotExist
	}
	if err != nil {
		return Attempt{}, err
	}
	i, err := decodeIntent(body)
	if err != nil {
		return Attempt{}, err
	}
	if i.Action == "update" && ReleaseID(i.Manifest) == id {
		return Attempt{ID: id, Outcome: "scheduled"}, nil
	}
	return Attempt{}, fs.ErrNotExist
}

func Request(directory string, key ed25519.PublicKey, intent Intent) error {
	if directory == "" {
		return errors.New("guest maintenance requires a supervisor")
	}
	if _, err := os.Stat(filepath.Join(directory, "intent.json")); err == nil {
		return errors.New("guest maintenance request already pending")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s, err := ReadState(directory)
	if err != nil {
		return err
	}
	if s.Attempt != nil && s.Attempt.Outcome == "testing" {
		return errors.New("guest release is undergoing health checks")
	}
	switch intent.Action {
	case "update":
		r, err := VerifyRelease(key, intent.Manifest, intent.Signature)
		if err != nil {
			return err
		}
		if !fs.ValidPath(intent.Artifact) || intent.Artifact == "." || strings.ContainsAny(intent.Artifact, "\\:") {
			return errors.New("release artifact must be a workspace-relative path")
		}
		if r.Generation <= s.Generation {
			return errors.New("release generation must advance the installed version")
		}
		if s.Attempt != nil && s.Attempt.ID == ReleaseID(intent.Manifest) {
			return errors.New("release has already been attempted; check its recorded result")
		}
	case "restart":
	default:
		return errors.New("invalid maintenance action")
	}
	return writeJSON(directory, "intent.json", intent)
}

func MarkHealthy(path string) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	now := time.Now()
	return os.Chtimes(path, now, now)
}

func decodeIntent(body []byte) (Intent, error) {
	var intent Intent
	if len(body) > 8192 {
		return intent, errors.New("guest maintenance intent exceeds size limit")
	}
	if err := json.Unmarshal(body, &intent); err != nil {
		return intent, err
	}
	if intent.Action != "restart" && intent.Action != "update" {
		return intent, errors.New("unknown maintenance action")
	}
	return intent, nil
}

func ReadState(dir string) (State, error) {
	var out State
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	if out.Slot != "" && out.Slot != "a" && out.Slot != "b" {
		return out, errors.New("invalid guest release slot")
	}
	return out, nil
}

func writeJSON(dir, name string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".openqz-state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func healthFile(dir string) string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return filepath.Join(dir, "healthy-"+hex.EncodeToString(raw[:]))
}

func slotFile(dir, slot string) string {
	name := "agent-" + slot
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func stageRelease(dir, workspace, slot string, i Intent, key ed25519.PublicKey, current State) (Release, error) {
	r, err := VerifyRelease(key, i.Manifest, i.Signature)
	if err != nil {
		return r, err
	}
	if r.Generation <= current.Generation || workspace == "" {
		return r, errors.New("release generation or upload workspace is invalid")
	}
	if !fs.ValidPath(i.Artifact) || i.Artifact == "." || strings.ContainsAny(i.Artifact, "\\:") {
		return r, errors.New("invalid release artifact path")
	}
	upload, err := os.OpenRoot(workspace)
	if err != nil {
		return r, err
	}
	defer upload.Close()
	st, err := upload.Lstat(i.Artifact)
	if err != nil || !st.Mode().IsRegular() || st.Size() != r.Size {
		return r, errors.New("release artifact is missing or has unexpected size")
	}
	src, err := openArtifact(upload, i.Artifact)
	if err != nil {
		return r, err
	}
	defer src.Close()
	st, err = src.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != r.Size {
		return r, errors.New("release artifact changed while opening")
	}
	dst, err := os.CreateTemp(dir, ".openqz-release-")
	if err != nil {
		return r, err
	}
	defer os.Remove(dst.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, r.Size+1))
	if err == nil && (n != r.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), r.SHA256)) {
		err = errors.New("release artifact SHA-256 mismatch")
	}
	if err == nil {
		err = dst.Chmod(0700)
	}
	if err == nil {
		err = dst.Sync()
	}
	err = errors.Join(err, dst.Close())
	if err != nil {
		return r, err
	}
	return r, os.Rename(dst.Name(), slotFile(dir, slot))
}
