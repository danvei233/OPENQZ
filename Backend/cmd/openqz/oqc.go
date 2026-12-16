package main

import (
	_ "embed"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:embed oqc-agent.md
var agentGuide string

func (s staticSite) serveOQC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	const dir = "downloads/oqc/"
	name := strings.TrimPrefix(r.URL.Path, "/"+dir)
	switch name {
	case "AGENT.md":
		origin := url.URL{Scheme: "https", Host: r.Host}
		if r.TLS == nil && (origin.Hostname() == "localhost" || origin.Hostname() == "127.0.0.1" || origin.Hostname() == "::1") {
			origin.Scheme = "http"
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, time.Time{}, strings.NewReader(strings.ReplaceAll(agentGuide, "{{ORIGIN}}", origin.String())))
	case "SHA256SUMS":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		s.serveFileOr404(w, r, dir+name)
	case "OpenQZC.exe", "OpenQZC":
		platform, file := "linux", "oqc"
		if name == "OpenQZC.exe" {
			platform, file = "windows", "oqc.exe"
		}
		arch := r.URL.Query().Get("arch")
		switch arch {
		case "x64", "amd64":
			arch = "amd64"
		case "x86", "386":
			arch = "386"
		case "arm64":
		default:
			http.Error(w, "arch: amd64, arm64, x86", 400)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
		s.serveFileOr404(w, r, dir+platform+"-"+arch+"/"+file)
	default:
		http.NotFound(w, r)
	}
}
