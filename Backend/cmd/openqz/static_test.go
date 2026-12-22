package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestBundledSiteIgnoresOldInstallation(t *testing.T) {
	old := t.TempDir()
	for _, name := range []string{"index.html", "stale.js"} {
		if err := os.WriteFile(filepath.Join(old, name), []byte("obsolete"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	previous := bundledWeb
	t.Cleanup(func() { bundledWeb = previous })
	bundledWeb = fstest.MapFS{
		"index.html":                    {Data: []byte("new portal")},
		"admin/index.html":              {Data: []byte("new admin")},
		"admin-instance.html":           {Data: []byte("new embed")},
		"downloads/oqc/linux-amd64/oqc": {Data: []byte("download")},
	}
	site, closeSite, err := openStaticSite(old, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer closeSite()
	for _, tc := range []struct {
		path, span string
		code       int
		body       string
	}{
		{"/", "", 200, "new portal"},
		{"/admin/", "", 200, "new admin"},
		{"/admin-instance.html", "", 200, "new embed"},
		{"/stale.js", "", 404, "404 page not found\n"},
		{"/downloads/oqc/OpenQZC?arch=amd64", "bytes=4-7", 206, "load"},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.span != "" {
			req.Header.Set("Range", tc.span)
		}
		w := httptest.NewRecorder()
		site.ServeHTTP(w, req)
		if w.Code != tc.code || w.Body.String() != tc.body {
			t.Fatalf("%s: %d %q", tc.path, w.Code, w.Body.String())
		}
	}
}
