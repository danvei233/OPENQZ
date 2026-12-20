package hyperv

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMediaCatalogRegistersStableVHDXIDs(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	path := filepath.Join(root, "template.vhdx")
	if err := os.WriteFile(path+".meta.json", []byte(`{"systemId":"debian12-custom","generation":2,"guestOs":"linux"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("test image"), 0600); err != nil {
		t.Fatal(err)
	}
	config.MediaRoots = []string{root}
	service := &Service{Config: config, Ledger: ledger}

	first, err := service.catalog(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Items[0].Kind != "image" || first.Items[0].ID <= 0 || first.Items[0].SystemID != "debian12-custom" {
		t.Fatalf("VHDX template was not registered: %#v", first.Items)
	}
	second, err := service.catalog(true)
	if err != nil {
		t.Fatal(err)
	}
	if second.Items[0].ID != first.Items[0].ID {
		t.Fatalf("media ID changed after rescan: %d -> %d", first.Items[0].ID, second.Items[0].ID)
	}
	resolved, err := service.mediaPath(second.Items[0].ID, second.Items[0].Ref, "image")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(got, want) {
		t.Fatalf("resolved template path %q, want %q", resolved, path)
	}
}

func TestCatalogSeesNestedAddAndDeleteDuringCacheLifetime(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	dir := filepath.Join(root, "templates")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	config.MediaRoots = []string{root}
	s := &Service{Config: config, Ledger: ledger}
	path := filepath.Join(dir, "new.vhdx")
	for i, count := range []int{0, 1, 0} {
		var err error
		if i == 1 {
			err = os.WriteFile(path, []byte("template"), 0600)
		}
		if i == 2 {
			err = os.Remove(path)
		}
		if err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(123456+int64(i), 0)
		if err = os.Chtimes(dir, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		c, err := s.catalog(false)
		if err != nil || len(c.Items) != count {
			t.Fatalf("step %d: items=%d err=%v", i, len(c.Items), err)
		}
	}
}
