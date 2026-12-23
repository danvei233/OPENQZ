package updater

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"openqz/update/updatesource"
)

func TestSignedPayloadAndReplacement(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Name = "openqz"
	gz.Write([]byte("verified replacement"))
	gz.Close()
	root := t.TempDir()
	path := filepath.Join(root, "download")
	os.WriteFile(path, buf.Bytes(), 0600)
	sums := []byte(fmt.Sprintf("# OpenQZ v2.0.0\n# update-schema: 1\n%x  %s\n", sha256.Sum256(buf.Bytes()), updatesource.Master.Asset()))
	sig := ed25519.Sign(priv, sums)
	if _, e := verifyPackage(updatesource.Master, pub, "v2.0.0", path, sums, sig); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []struct {
		tag       string
		sums, sig []byte
	}{
		{"v1.0.0", sums, sig}, {"v2.0.0", sums, nil}, {"v2.0.0", append(sums, '!'), sig},
	} {
		if _, e := verifyPackage(updatesource.Master, pub, bad.tag, path, bad.sums, bad.sig); e == nil {
			t.Fatal("invalid signature/tag accepted")
		}
	}
	for _, replace := range [][2]string{{"schema: 1", "schema: 2"}, {updatesource.Master.Asset(), "../" + updatesource.Master.Asset()}} {
		other := bytes.ReplaceAll(sums, []byte(replace[0]), []byte(replace[1]))
		if _, e := verifyPackage(updatesource.Master, pub, "v2.0.0", path, other, ed25519.Sign(priv, other)); e == nil {
			t.Fatal("unsafe package accepted")
		}
	}
	exe := filepath.Join(root, "program")
	old := []byte("original binary")
	os.WriteFile(exe, old, 0755)
	input, e := verifyPackage(updatesource.Master, pub, "v2.0.0", path, sums, sig)
	if e != nil {
		t.Fatal(e)
	}
	backup := filepath.Join(root, "old")
	if e = replaceBinary(exe, backup, input); e != nil {
		t.Fatal(e)
	}
	current, _ := os.ReadFile(exe)
	if string(current) != "verified replacement" {
		t.Fatal(string(current))
	}
	if e = restoreBinary(exe, backup, fileDigest(old)); e != nil {
		t.Fatal(e)
	}
	current, _ = os.ReadFile(exe)
	if !bytes.Equal(current, old) {
		t.Fatal("failed restore")
	}
	os.WriteFile(path, []byte("bad"), 0600)
	if _, e = verifyPackage(updatesource.Master, pub, "v2.0.0", path, sums, sig); e == nil {
		t.Fatal("tamper accepted")
	}
}

type memoryStore struct{ data []byte }

func (s *memoryStore) LoadUpdateSettings() ([]byte, error) { return s.data, nil }
func (s *memoryStore) SaveUpdateSettings(b []byte) error   { s.data = b; return nil }
func TestEnrollmentAndReplay(t *testing.T) {
	repo := new(memoryStore)
	m, err := New("v1.1.0", repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Status("alice").Settings; got != (Settings{"auto", "release", true}) {
		t.Fatal(got)
	}
	cfg := Settings{"github", "beta", false}
	if m.Configure("alice", "000000", cfg) == nil {
		t.Fatal("missing TOTP accepted")
	}
	key, err := m.Enroll("alice")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(key.Secret(), time.Now())
	if err = m.Configure("alice", code, cfg); err != nil {
		t.Fatal(err)
	}
	m, err = New("v1.1.0", repo)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Status("alice").TOTPEnabled || m.Status("bob").TOTPEnabled || m.Status("bob").Settings != cfg {
		t.Fatal("wrong settings or account")
	}
	if m.Configure("alice", code, cfg) == nil {
		t.Fatal("replayed code accepted")
	}
	if _, err = m.Enroll("alice"); err == nil {
		t.Fatal("re-enroll allowed")
	}
}
