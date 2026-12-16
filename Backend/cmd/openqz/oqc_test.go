package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOQCDownloadRoutes(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "downloads", "oqc", "windows-386")
	os.MkdirAll(target, 0700)
	os.WriteFile(filepath.Join(target, "oqc.exe"), []byte("binary"), 0600)
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	site := staticSite{root: root}
	for path, status := range map[string]int{"AGENT.md": 200, "OpenQZC.exe?arch=x86": 200, "OpenQZC.exe?arch=../": 400, "OpenQZC?arch=amd64": 404, "missing": 404} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://example.org/downloads/oqc/"+path, nil)
		site.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(path, w.Code)
		}
		if path == "AGENT.md" && (!strings.Contains(w.Body.String(), "https://example.org/api/v1/portal") || strings.Contains(w.Body.String(), "{{ORIGIN}}")) {
			t.Fatal("guide origin")
		}
		if path == "OpenQZC.exe?arch=x86" && (w.Body.String() != "binary" || !strings.Contains(w.Header().Get("Content-Disposition"), "oqc.exe")) {
			t.Fatal("download failed")
		}
	}
}
