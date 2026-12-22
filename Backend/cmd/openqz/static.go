package main

import (
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
)

const embedPath = "/admin-instance.html"

// Release builds set this to the entire web tree for the running binary.
var bundledWeb fs.FS

// Only Vite content-hashed assets can be reused across releases.
var portalAsset = regexp.MustCompile(`^assets/[^/]+-[A-Za-z0-9_-]{8}\.(js|css|woff2?|png|webp|svg|ico)$`)

type staticSite struct {
	root *os.Root
	api  http.Handler
}

func openStaticSite(dir string, api http.Handler) (http.Handler, func() error, error) {
	var root *os.Root
	closeSite := func() error { return nil }
	if bundledWeb == nil {
		var err error
		root, err = os.OpenRoot(dir)
		if err != nil {
			return nil, nil, err
		}
		closeSite = root.Close
	}
	for _, name := range []string{"index.html", "admin/index.html", strings.TrimPrefix(embedPath, "/")} {
		file, info, err := regularFile(root, name)
		if err != nil {
			_ = closeSite()
			return nil, nil, fmt.Errorf("required web file %s: %w", name, err)
		}
		_ = file.Close()
		if info.Size() == 0 {
			_ = closeSite()
			return nil, nil, fmt.Errorf("required web file %s is empty", name)
		}
	}
	return staticSite{root: root, api: api}, closeSite, nil
}

func (s staticSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !validRequestPath(r) {
		http.NotFound(w, r)
		return
	}
	p := r.URL.Path
	if p == "/install" || p == "/install/" {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/admin/", http.StatusSeeOther)
		} else {
			http.Error(w, "已完成安装", http.StatusConflict)
		}
		return
	}
	if p == "/api" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/index.php/api/cloud/") || p == "/host-console" || strings.HasPrefix(p, "/host-console/") {
		s.api.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if strings.HasPrefix(p, "/downloads/oqc/") {
		s.serveOQC(w, r)
		return
	}
	if p == "/admin" {
		target := "/admin/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	if p == embedPath && r.URL.EscapedPath() != p {
		http.NotFound(w, r)
		return
	}
	if p == "/" || p == "/admin/" {
		s.serveFileOr404(w, r, strings.TrimPrefix(p, "/")+"index.html")
		return
	}
	if !strings.HasSuffix(p, "/") && s.serveFile(w, r, strings.TrimPrefix(p, "/")) {
		return
	}
	w.Header().Add("Vary", "Accept")
	if htmlNavigation(r, p) {
		index := "index.html"
		if strings.HasPrefix(p, "/admin/") {
			index = "admin/index.html"
		}
		s.serveFileOr404(w, r, index)
		return
	}
	http.NotFound(w, r)
}

func (s staticSite) serveFileOr404(w http.ResponseWriter, r *http.Request, name string) {
	if !s.serveFile(w, r, name) {
		http.NotFound(w, r)
	}
}

func (s staticSite) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	file, info, err := regularFile(s.root, name)
	if err != nil {
		return false
	}
	defer file.Close()
	if strings.HasPrefix(name, "remote/") {
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		switch path.Ext(name) {
		case ".wasm":
			w.Header().Set("Content-Type", "application/wasm")
		case ".mjs":
			w.Header().Set("Content-Type", "text/javascript")
		}
	}
	if r.URL.Path == embedPath {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
	}
	if strings.HasSuffix(name, ".html") {
		w.Header().Set("Cache-Control", "no-cache")
	} else if portalAsset.MatchString(name) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	return true
}

func regularFile(root *os.Root, name string) (io.ReadSeekCloser, fs.FileInfo, error) {
	files := bundledWeb
	if root != nil {
		files = root.FS()
	}
	info, err := fs.Stat(files, name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrNotExist
	}
	file, err := files.Open(name)
	if err != nil {
		return nil, nil, err
	}
	// Both embed.FS and os.Root.FS provide seekable regular files for range requests.
	return file.(io.ReadSeekCloser), info, nil
}

func htmlNavigation(r *http.Request, p string) bool {
	if path.Ext(strings.TrimSuffix(p, "/")) != "" {
		return false
	}
	section, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(p, "/admin/"), "/"), "/")
	switch section {
	case "assets", "images", "mmui", "models", "vnc":
		return false
	}
	for _, header := range r.Header.Values("Accept") {
		for _, value := range strings.Split(header, ",") {
			kind, params, err := mime.ParseMediaType(value)
			if err == nil && kind == "text/html" && params["q"] != "0" {
				return true
			}
		}
	}
	return false
}

func validRequestPath(r *http.Request) bool {
	p := r.URL.Path
	escaped := strings.ToLower(r.URL.EscapedPath())
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") || strings.Contains(p, "//") || strings.Contains(escaped, "%2f") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
