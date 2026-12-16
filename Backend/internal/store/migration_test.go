package store_test

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestLegacyAdminMigration(t *testing.T) {
	path := t.TempDir() + "/legacy.db"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("sample-admin"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE openqz_admins (username text PRIMARY KEY, password_hash text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO openqz_admins (username, password_hash) VALUES (?, ?)", "admin", string(hash)).Error; err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	repository, err := store.Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	account, err := repository.Admin(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !account.Super {
		t.Fatal("legacy admin lost administrator privileges")
	}
	service := master.New(repository, nil)
	if _, err := service.LoginAdmin(context.Background(), "admin", "sample-admin"); err != nil {
		t.Fatalf("legacy admin login: %v", err)
	}
}
