package store

import (
	"context"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"
	"openqz/internal/legacyqz"
)

func TestRestoreLegacyCredentialsPreservesChangedPasswords(t *testing.T) {
	ctx := context.Background()
	repo, err := Open("sqlite", filepath.Join(t.TempDir(), "openqz.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	hash, err := bcrypt.GenerateFromPassword([]byte("Original-Panel"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	source := []map[string]string{}
	for _, id := range []string{"1", "2", "3"} {
		stable := legacyqz.ID("instance", id)
		row := instanceRow{ID: stable, Name: "guest-" + id, State: "running", PanelHash: string(hash), NetworkJSON: "{}"}
		if id == "2" {
			if err := repo.db.Create(&taskRow{ID: "changed", InstanceID: stable, Action: "reinstall", State: "succeeded"}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if id == "3" {
			row.Name = "different-guest"
		}
		if err := repo.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		source = append(source, map[string]string{"id": id, "host_name": "guest-" + id, "panel_password": "Original-Panel", "os_password": "Original-System", "traffic": "500"})
	}
	counts, err := repo.RestoreLegacyCredentials(ctx, source)
	if err != nil || counts != (LegacyCredentialCounts{Panel: 2, System: 1}) {
		t.Fatalf("credential restore counts: %+v, %v", counts, err)
	}
	for _, id := range []string{"1", "2", "3"} {
		stable := legacyqz.ID("instance", id)
		got, err := repo.InstanceCredentials(ctx, stable)
		if err != nil || (got.PanelPassword == "Original-Panel") != (id != "3") || (got.SystemPassword == "Original-System") != (id == "1") {
			t.Fatal("archived credentials restored to the wrong instance")
		}
		var row instanceRow
		if err := repo.db.Where("id = ?", stable).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.PanelPassword != got.PanelPassword || row.SystemPassword != got.SystemPassword {
			t.Fatal("stored password does not match restored plaintext")
		}
	}
	counts, err = repo.RestoreLegacyCredentials(ctx, source)
	if err != nil || counts != (LegacyCredentialCounts{}) {
		t.Fatalf("second restore counts: %+v, %v", counts, err)
	}
}
