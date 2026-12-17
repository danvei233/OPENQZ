package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"openqz/internal/master"
	"openqz/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstall(t *testing.T) {
	for _, driver := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "openqz.json")
			dsn := os.Getenv("OPENQZ_TEST_" + strings.ToUpper(driver) + "_DSN")
			if driver != "sqlite" && dsn == "" {
				t.Skip("requires dedicated empty test database")
			}
			h := &installer{path: path, token: "test-code", done: make(chan struct{})}
			send := func(code, url string) int {
				data, _ := json.Marshal(map[string]string{"token": code, "publicURL": url, "username": "owner", "password": "Install-test123", "dbDriver": driver, "dbDSN": dsn})
				r := httptest.NewRequest("POST", "/install", bytes.NewReader(data))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code >= 500 {
					t.Log(w.Body.String())
				}
				return w.Code
			}
			if send("bad", "https://example.test") != 403 || send("test-code", "https://x@y.test") != 400 {
				t.Fatal("invalid input accepted")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("created config before validation")
			}
			if got := send("test-code", "https://example.test/"); got != 200 {
				t.Fatalf("install %d", got)
			}
			if send("test-code", "https://example.test") != 409 {
				t.Fatal("installation replay allowed")
			}
			raw, err := os.ReadFile(path)
			if err != nil || bytes.Contains(raw, []byte("Install-test123")) || bytes.Contains(raw, []byte("test-code")) {
				t.Fatal("configuration secret handling")
			}
			cfg, err := loadInstall(path)
			if err != nil || cfg.PublicURL != "https://example.test" {
				t.Fatal("cannot reload")
			}
			key, err := readStorageKey(cfg.StorageKey)
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(driver, cfg.DBDSN, key)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.HostControl(); err != nil {
				t.Fatal(err)
			}
			if _, err = master.New(db, nil).LoginAdmin(context.Background(), "owner", "Install-test123"); err != nil {
				t.Fatal(err)
			}
			h.path = filepath.Join(dir, "alternate.json")
			h.done = make(chan struct{})
			if send("test-code", "https://example.test") != 409 {
				t.Fatal("accepted nonempty DB")
			}
		})
	}
}
