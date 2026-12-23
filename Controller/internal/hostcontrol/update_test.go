package hostcontrol

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"openqz/controller/internal/storage"
)

func TestControllerUpdateSettingsSurviveRestartOnlyForBoundIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.sqlite")
	newIdentity := func() Identity {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return Identity{key: key}
	}
	open := func() *storage.Store {
		db, err := storage.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	identity := newIdentity()
	db := open()
	repo, err := identity.UpdateSettings(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	if b, err := repo.LoadUpdateSettings(); err != nil || len(b) != 0 {
		t.Fatalf("empty settings: %v %v", b, err)
	}
	if err := repo.SaveUpdateSettings([]byte("first value")); err != nil {
		t.Fatal(err)
	}
	value := []byte("controller-private-authenticator-seed")
	if err := repo.SaveUpdateSettings(value); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, value) {
		t.Fatalf("expected encrypted settings: %v", err)
	}
	db = open()
	defer db.Close()
	repo, err = identity.UpdateSettings(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	if b, err := repo.LoadUpdateSettings(); err != nil || !bytes.Equal(b, value) {
		t.Fatalf("restart failed to recover last saved settings: %v", err)
	}
	other, err := newIdentity().UpdateSettings(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.LoadUpdateSettings(); err == nil {
		t.Fatal("a different host identity read the settings")
	}
	if err := db.DB().Exec("UPDATE controller_update_settings SET data = X'00'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.LoadUpdateSettings(); err == nil {
		t.Fatal("corrupt settings unexpectedly restored enrollment access")
	}
}
