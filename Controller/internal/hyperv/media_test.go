package hyperv

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMediaCatalogRegistersStableVHDXIDs(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	path := filepath.Join(root, "template.vhdx")
	if err := os.WriteFile(path+".meta.json", []byte(`{"systemId":"debian12-custom","displayName":"Debian 12","generation":2,"guestOs":"linux","virtualSize":21474836480}`), 0600); err != nil {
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

func TestCatalogRequiresExplicitUniqueMetadata(t *testing.T) {
	for _, platform := range []string{"hyperv", "pve"} {
		t.Run(platform, func(t *testing.T) {
			config, ledger := fixture(t)
			root := t.TempDir()
			config.MediaRoots = []string{root}
			ext := "-guest.vhdx"
			if platform == "pve" {
				ext = "-guest.qcow2"
				config.VSOCK = map[string]string{}
			}
			config.MediaOwners = map[string]string{mediaKey(root, "windows"+ext): "windows", mediaKey(root, "debian"+ext): "linux"}
			s := &Service{Config: config, Ledger: ledger}
			code := "WIN11-" + strings.Repeat("a", 130)
			for name, sidecar := range map[string]string{
				"windows" + ext: "",
				"empty" + ext:   "{}",
				"partial" + ext: `{"guestOs":"windows","systemId":"partial","generation":2,"virtualSize":1024}`,
				"linux" + ext:   `{"guestOs":"linux","displayName":"Debian","generation":1,"virtualSize":1024}`,
				"debian" + ext:  `{"guestOs":"windows","displayName":"Windows 11","fingerprint":"` + code + `","generation":2,"virtualSize":1024}`,
				"dup" + ext:     `{"guestOs":"windows","displayName":"Duplicate","systemId":"DUP","generation":2,"virtualSize":1024}`,
				"other" + ext:   `{"guestOs":"linux","displayName":"Other","systemId":"dup","generation":1,"virtualSize":1024}`,
				"broken.iso":    "{",
				"tags.iso":      `{"systemId":"tags","displayName":"Linux","osType":"linux","tags":["linux"]}`,
				"unsafe.iso":    `{"systemId":"../x","displayName":"Bad","guestOs":"windows"}`,
				"alias.iso":     `{"systemId":"a","fingerprint":"b","displayName":"Conflict","guestOs":"linux"}`,
				"rescue.iso":    `{"systemId":"rescue","displayName":"Rescue","guestOs":"other"}`,
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte("test"), 0600); err != nil {
					t.Fatal(err)
				}
				if sidecar != "" {
					if err := os.WriteFile(filepath.Join(root, name+".meta.json"), []byte(sidecar), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			items, err := s.catalog(true)
			if err != nil || len(items.Items) != 2 {
				t.Fatalf("catalog: %+v, err=%v", items.Items, err)
			}
			for _, item := range items.Items {
				if item.OSFrom != "meta" || !(item.SystemID == code && item.GuestOS == "windows" && item.DisplayName == "Windows 11" || item.SystemID == "rescue" && item.Kind == "iso") {
					t.Fatalf("unverified metadata: %+v", item)
				}
			}
			candidates, err := s.MediaCandidates(t.Context())
			if err != nil || len(candidates) != 12 {
				t.Fatalf("candidates: %+v, err=%v", candidates, err)
			}
			for _, c := range candidates {
				if c.Status != "ready" && c.Reason == "" || strings.EqualFold(c.SystemID, "dup") && c.Status != "duplicate" {
					t.Fatalf("missing diagnostic: %+v", c)
				}
			}
		})
	}
}

func TestUpdateMediaMetaPreservesExtraFieldsAndInvalidatesCatalog(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	config.MediaRoots = []string{root}
	s := &Service{Config: config, Ledger: ledger}
	path := filepath.Join(root, "debian-guest.vhdx")
	if err := os.WriteFile(path, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	candidate := func() MediaCandidate {
		t.Helper()
		items, err := s.MediaCandidates(t.Context())
		if err != nil || len(items) != 1 {
			t.Fatalf("candidates=%v err=%v", items, err)
		}
		return items[0]
	}
	initial := candidate()
	if initial.Status != "missing" {
		t.Fatal(initial)
	}
	edit := MediaMetaEdit{Ref: "../bad", Version: initial.Version, SystemID: "debian-12", DisplayName: "Debian", GuestOS: "linux", Generation: 2, VirtualSize: 32 << 30}
	if err := s.UpdateMediaMeta(t.Context(), edit); err == nil {
		t.Fatal("accepted unregistered reference")
	}
	edit.Ref = initial.Ref
	edit.OSType = "windows"
	if err := s.UpdateMediaMeta(t.Context(), edit); err == nil {
		t.Fatal("accepted conflicting operating system metadata")
	}
	edit.OSType = "debian"
	if err := s.UpdateMediaMeta(t.Context(), edit); err != nil {
		t.Fatal(err)
	}
	first, err := s.catalog(false)
	if err != nil || len(first.Items) != 1 || first.Items[0].OSType != "debian" {
		t.Fatalf("catalog: %v err=%v", first, err)
	}
	edit.Version = candidate().Version
	if err := os.WriteFile(path+".meta.json", []byte(`{"fingerprint":"debian-12","displayName":"Debian","guestOs":"linux","generation":2,"virtualSize":34359738368,"tags":["custom"],"extra":{"serial":1234567890123456789}}`), 0600); err != nil {
		t.Fatal(err)
	}
	edit.GuestOS, edit.OSType, edit.DisplayName = "windows", "windows", "Windows Server"
	if err := s.UpdateMediaMeta(t.Context(), edit); err == nil {
		t.Fatal("stale update overwrote an external edit")
	}
	edit.Version = candidate().Version
	if err := s.UpdateMediaMeta(t.Context(), edit); err != nil {
		t.Fatal(err)
	}
	after, err := s.catalog(false)
	if err != nil || len(after.Items) != 1 || after.Revision == first.Revision || after.Items[0].ID != first.Items[0].ID || after.Items[0].GuestOS != "windows" {
		t.Fatalf("updated catalog: %v err=%v", after, err)
	}
	var raw struct {
		Tags  []string
		Extra struct{ Serial int64 }
	}
	data, err := os.ReadFile(path + ".meta.json")
	if err != nil || json.Unmarshal(data, &raw) != nil || raw.Extra.Serial != 1234567890123456789 || len(raw.Tags) != 1 || raw.Tags[0] != "custom" {
		t.Fatalf("metadata not preserved: %s err=%v", data, err)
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
	if err := os.WriteFile(path+".meta.json", []byte(`{"systemId":"new","displayName":"Debian","generation":2,"guestOs":"linux","virtualSize":21474836480}`), 0600); err != nil {
		t.Fatal(err)
	}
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

func TestMediaMetaEditsSerializeFingerprintClaims(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	config.MediaRoots = []string{root}
	s := &Service{Config: config, Ledger: ledger}
	for _, name := range []string{"a.iso", "b.iso"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.MediaCandidates(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatalf("candidates=%v err=%v", rows, err)
	}
	results := make(chan error, 2)
	for i, id := range []string{"ISO-test", "iso-TEST"} {
		go func() {
			results <- s.UpdateMediaMeta(t.Context(), MediaMetaEdit{
				Ref: rows[i].Ref, Version: rows[i].Version, GuestOS: "other", SystemID: id, DisplayName: "Recovery",
			})
		}()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("exactly one claim should succeed, got %v and %v", first, second)
	}
	ready, err := s.catalog(true)
	if err != nil || len(ready.Items) != 1 {
		t.Fatalf("catalog=%v err=%v", ready, err)
	}
}

func TestMediaMetaRejectsSymlinkAndChangedSource(t *testing.T) {
	config, ledger := fixture(t)
	root := t.TempDir()
	config.MediaRoots = []string{root}
	s := &Service{Config: config, Ledger: ledger}
	path := filepath.Join(root, "disk.iso")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := s.MediaCandidates(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("candidates=%v err=%v", items, err)
	}
	edit := MediaMetaEdit{Ref: items[0].Ref, Version: items[0].Version, DisplayName: "Rescue", GuestOS: "other", SystemID: "rescue"}
	if err := os.WriteFile(path, []byte("new image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateMediaMeta(t.Context(), edit); err == nil {
		t.Fatal("metadata assigned to a changed image")
	}
	external := filepath.Join(t.TempDir(), "external")
	if err := os.WriteFile(external, []byte(`{"guestOs":"linux","displayName":"Outside","systemId":"outside"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, path+".meta.json"); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	items, err = s.MediaCandidates(t.Context())
	if err != nil || len(items) != 1 || items[0].Status != "invalid" || items[0].Version != "" {
		t.Fatalf("linked sidecar visible: %v err=%v", items, err)
	}
	edit.Version = items[0].Version
	if err := s.UpdateMediaMeta(t.Context(), edit); err == nil {
		t.Fatal("updated a linked sidecar")
	}
}
