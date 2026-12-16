package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strings"

	"openqz/controller/internal/domain/plugin"
	"openqz/controller/sdk"
)

const MaxLogo = 512 << 10
const MaxWeb = 8 << 20
const MaxWebFile = 4 << 20

var webPart = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$`)
var moduleName = regexp.MustCompile(`^\./[A-Za-z0-9_/-]{1,100}$`)
var pageID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

func AssetType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	}
	return ""
}
func WebAssetName(name string) bool {
	if len(name) > 256 || !fs.ValidPath(name) || strings.HasPrefix(name, "_openice") || AssetType(name) == "" {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if !webPart.MatchString(segment) {
			return false
		}
	}
	return true
}

func checkPresentation(m sdk.Manifest) error {
	if m.ProjectURL != "" {
		u, err := url.Parse(m.ProjectURL)
		if len(m.ProjectURL) > 2048 || err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("project_url must be an absolute HTTP(S) link")
		}
	}
	if len(m.License) > 256 {
		return errors.New("license exceeds 256 bytes")
	}
	if m.Logo != "" && m.Logo != "runtime" && m.Logo != "logo.png" && m.Logo != "logo.jpg" && m.Logo != "logo.gif" {
		return errors.New("logo must be runtime, logo.png, logo.jpg or logo.gif")
	}
	if err := checkWebPages(m); err != nil {
		return err
	}
	for _, r := range m.Routes {
		if e := checkEndpoint(r.Docs); e != nil {
			return fmt.Errorf("route %s %s: %w", r.Method, r.Path, e)
		}
	}
	for _, f := range m.Functions {
		if e := checkEndpoint(f.Docs); e != nil {
			return fmt.Errorf("function %s: %w", f.Name, e)
		}
	}
	return plugin.ValidateConfigSchema(m.ConfigSchema)
}

func checkWebPages(m sdk.Manifest) error {
	if m.Web != nil && (m.Web.ID != "" || len(m.WebPages) != 0 || len(m.Sidebar) != 0) {
		return errors.New("web is the legacy single page; use web_pages for navigation entries")
	}
	if len(m.WebPages) > 32 || len(m.Sidebar) > len(m.WebPages) {
		return errors.New("web_pages or sidebar exceeds its entry limit")
	}
	pages := make(map[string]bool, len(m.WebPages))
	names := make(map[string]bool, len(m.Functions))
	for _, f := range m.Functions {
		names[f.Name] = true
	}
	hasDefault := false
	for _, w := range m.DeclaredWebPages() {
		if m.Web == nil && (!pageID.MatchString(w.ID) || pages[w.ID] || strings.TrimSpace(w.Title) == "") {
			return fmt.Errorf("invalid or duplicate web page %q", w.ID)
		}
		if w.Default && hasDefault {
			return errors.New("only one web page can be default")
		}
		hasDefault = hasDefault || w.Default
		pages[w.ID] = true
		if len(w.Title) > 128 || !WebAssetName(w.Entry) || !strings.HasPrefix(AssetType(w.Entry), "text/javascript") || !moduleName.MatchString(w.Module) {
			return fmt.Errorf("invalid title, entry or module for web page %q", w.ID)
		}
		if len(w.Calls) > 64 {
			return fmt.Errorf("too many allowed calls for web page %q", w.ID)
		}
		seen := make(map[string]bool, len(w.Calls))
		for _, name := range w.Calls {
			if !names[name] || seen[name] {
				return fmt.Errorf("unknown or duplicate call %q for web page %q", name, w.ID)
			}
			seen[name] = true
		}
	}
	seen := make(map[string]bool, len(m.Sidebar))
	for _, entry := range m.Sidebar {
		if !pages[entry.Page] || seen[entry.Page] || len(entry.Label) > 128 || (entry.Label != "" && strings.TrimSpace(entry.Label) == "") {
			return fmt.Errorf("invalid or duplicate sidebar entry for %q", entry.Page)
		}
		seen[entry.Page] = true
	}
	return nil
}

func checkEndpoint(d *sdk.EndpointDocs) error {
	if d == nil {
		return nil
	}
	if len(d.Summary) > 4096 || len(d.Input) > 16384 || len(d.Output) > 16384 || len(d.Examples) > 16 {
		return errors.New("endpoint documentation exceeds limits")
	}
	for _, x := range []json.RawMessage{d.Input, d.Output} {
		if len(x) > 0 && !json.Valid(x) {
			return errors.New("model must be valid JSON")
		}
	}
	for _, ex := range d.Examples {
		if len(ex.Name) > 160 {
			return errors.New("example name is too long")
		}
		for _, x := range []json.RawMessage{ex.Input, ex.Output} {
			if len(x) > 0 && (len(x) > 8192 || !json.Valid(x)) {
				return errors.New("invalid or oversized example")
			}
		}
	}
	return nil
}

func presentationEntries(m sdk.Manifest, files map[string]*zip.File) error {
	if m.Logo != "" && m.Logo != "runtime" {
		if f := files[m.Logo]; f == nil || f.UncompressedSize64 == 0 || f.UncompressedSize64 > MaxLogo {
			return errors.New("missing or oversized declared logo")
		}
	}
	pages := m.DeclaredWebPages()
	if len(pages) == 0 {
		return nil
	}
	for _, page := range pages {
		if f := files["ui/"+page.Entry]; f == nil || f.UncompressedSize64 == 0 {
			return fmt.Errorf("missing federation entry %q for page %q", page.Entry, page.ID)
		}
	}
	var total uint64
	count := 0
	for name, f := range files {
		if !strings.HasPrefix(name, "ui/") {
			continue
		}
		count++
		n := strings.TrimPrefix(name, "ui/")
		total += f.UncompressedSize64
		if count > 128 || total > MaxWeb || f.UncompressedSize64 > MaxWebFile || !WebAssetName(n) {
			return fmt.Errorf("invalid or oversized web asset %q", n)
		}
	}
	return nil
}

func readAsset(f *zip.File, max int64) ([]byte, error) {
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := io.ReadAll(io.LimitReader(r, max+1))
	if e == nil && (len(b) > int(max) || uint64(len(b)) != f.UncompressedSize64) {
		e = errors.New("asset exceeds its declared size")
	}
	return b, e
}

func (a Archive) BundledLogo() ([]byte, error) {
	name := a.Manifest.Logo
	if name == "" || name == "runtime" {
		return nil, nil
	}
	h, z, _, e := openBundle(a.File)
	if e != nil {
		return nil, e
	}
	defer h.Close()
	for _, f := range z.File {
		if f.Name == name && f.Method == zip.Store && f.Mode().IsRegular() {
			return readAsset(f, MaxLogo)
		}
	}
	return nil, errors.New("declared logo has disappeared; rescan required")
}

// LoadWeb builds a private snapshot of the approved archive. All checks use
// one open handle; replacing the ZIP on disk does not replace running UI code.
func (a Archive) LoadWeb(cs Contracts, approved string) (map[string][]byte, error) {
	if len(a.Manifest.DeclaredWebPages()) == 0 {
		return nil, nil
	}
	h, z, size, e := openBundle(a.File)
	if e != nil {
		return nil, e
	}
	defer h.Close()
	packed, files, e := inspect(z, cs)
	if e != nil {
		return nil, e
	}
	expected, _ := json.Marshal(a.Manifest)
	actual, _ := json.Marshal(packed)
	if !bytes.Equal(expected, actual) {
		return nil, errors.New("web manifest changed; rescan required")
	}
	stamp, e := Digest(io.NewSectionReader(h, 0, size))
	if e != nil || stamp != approved {
		return nil, errors.New("web archive changed before launch")
	}
	out := map[string][]byte{}
	for name, f := range files {
		if !strings.HasPrefix(name, "ui/") {
			continue
		}
		b, e := readAsset(f, MaxWebFile)
		if e != nil {
			return nil, e
		}
		out[strings.TrimPrefix(name, "ui/")] = b
	}
	// Catch an in-place write while the presentation snapshot was being read.
	stamp, e = Digest(io.NewSectionReader(h, 0, size))
	if e != nil || stamp != approved {
		return nil, errors.New("web archive changed while reading assets")
	}
	return out, nil
}

func validEntryName(name string) bool {
	return name == "manifest.json" || imageName.MatchString(name) || name == "logo.png" || name == "logo.jpg" || name == "logo.gif" || strings.HasPrefix(name, "ui/") && WebAssetName(strings.TrimPrefix(name, "ui/"))
}
