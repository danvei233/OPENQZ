// Package bundle inspects archives without executing code. An Extract operation
// rechecks the same open archive handle before publishing an immutable image.
package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Masterminds/semver/v3"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"io"
	"io/fs"
	"net/http"
	contracts "openqz/controller/Interface"
	"openqz/controller/sdk"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const MaxArchive = 1 << 30
const maxImage = 256 << 20

var pkgRE = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)
var ident = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,95}$`)
var check = validator.New()

type Archive struct {
	File     string
	Manifest sdk.Manifest
	Platform string
}
type Contract struct {
	Name        string                         `json:"name"`
	Description string                         `json:"description,omitempty"`
	Prefix      string                         `json:"prefix,omitempty"`
	Exclusive   *bool                          `json:"unique,omitempty"`
	Routes      []sdk.Route                    `json:"routes"`
	Functions   []string                       `json:"functions"`
	Descriptor  string                         `json:"proto_descriptor,omitempty"`
	ProtoFuncs  map[string]*sdk.ProtoSignature `json:"proto_functions,omitempty"`
	methods     protoMethods
}
type Contracts map[string]Contract

func LoadContracts(dir string) (Contracts, error) {
	out := Contracts{}
	read := func(f fs.FS, custom bool) error {
		entries, e := fs.ReadDir(f, ".")
		if e != nil {
			return e
		}
		for _, en := range entries {
			if en.IsDir() || !strings.HasSuffix(en.Name(), ".json") {
				continue
			}
			if custom && contracts.BuiltIn(strings.TrimSuffix(en.Name(), ".json")) {
				continue
			}
			b, e := fs.ReadFile(f, en.Name())
			if e != nil {
				return e
			}
			var c Contract
			if e = json.Unmarshal(b, &c); e != nil {
				return e
			}
			if en.Name() != c.Name+".json" {
				return fmt.Errorf("invalid contract %s", en.Name())
			}
			if e := c.LoadProto(dir); e != nil {
				return fmt.Errorf("invalid contract %s: %w", en.Name(), e)
			}
			if e := ValidateContract(c, out); e != nil {
				return fmt.Errorf("invalid contract %s: %w", en.Name(), e)
			}
			out[c.Name] = c
		}
		return nil
	}
	if e := read(contracts.Files, false); e != nil {
		return nil, e
	}
	if _, e := os.Stat(dir); e == nil {
		if e = read(os.DirFS(dir), true); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	return out, nil
}
func Validate(m sdk.Manifest, cs Contracts) error {
	if err := checkPresentation(m); err != nil {
		return err
	}
	if !pkgRE.MatchString(m.Package) || len(m.Package) > 128 || !filepath.IsLocal(m.Package) {
		return errors.New("invalid reverse-domain package")
	}
	for _, s := range []string{m.Name, m.Author} {
		if e := check.Var(s, "required,max=2048"); e != nil {
			return e
		}
	}
	if e := check.Var(m.Description, "required,max=16384"); e != nil {
		return e
	}
	if _, e := semver.StrictNewVersion(m.Version); e != nil {
		return e
	}
	for p, v := range m.Dependencies {
		if p != "core" && (!pkgRE.MatchString(p) || len(p) > 128 || !filepath.IsLocal(p)) {
			return fmt.Errorf("invalid dependency %s", p)
		}
		if _, e := semver.NewConstraint(v); e != nil {
			return e
		}
	}
	r, err := validateRoutes(m.Routes)
	if err != nil {
		return err
	}
	f := map[string]bool{}
	for _, x := range m.Functions {
		if !ident.MatchString(x.Name) || f[x.Name] {
			return fmt.Errorf("invalid or duplicate function %s", x.Name)
		}
		f[x.Name] = true
	}
	seen := map[string]bool{}
	for _, t := range m.Types {
		c, ok := cs[t]
		if !ok || seen[t] {
			return fmt.Errorf("unknown or duplicate interface %q", t)
		}
		seen[t] = true
		for _, x := range c.Routes {
			if !r[x.Method+" "+x.Path] {
				return fmt.Errorf("%s requires %s %s", t, x.Method, x.Path)
			}
		}
		for _, n := range c.Functions {
			if !f[n] {
				return fmt.Errorf("%s requires function %s", t, n)
			}
		}
	}
	if !seen[BaseContract] {
		return errors.New("plugin type is required")
	}
	return validateProtoBindings(m, cs)
}
func validateRoutes(routes []sdk.Route) (map[string]bool, error) {
	methods := map[string]bool{"GET": true, "PUT": true, "POST": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true}
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if seen[key] || !methods[r.Method] || !strings.HasPrefix(r.Path, "/") || path.Clean(r.Path) != r.Path || strings.ContainsAny(r.Path, "?#\\%\r\n") {
			return nil, fmt.Errorf("invalid or duplicate route %s", key)
		}
		if r.InputLocation != "" && r.InputLocation != "body" && r.InputLocation != "query" {
			return nil, fmt.Errorf("invalid Protobuf input location for %s", key)
		}
		if r.Proto == nil && (r.InputLocation != "" || len(r.RequiredFields) != 0) {
			return nil, fmt.Errorf("Protobuf input rules require a Protobuf signature for %s", key)
		}
		if r.InputLocation == "body" && r.Method != http.MethodPost {
			return nil, fmt.Errorf("Protobuf body binding requires a POST route: %s", key)
		}
		seen[key] = true
	}
	return seen, checkRouteTree(routes)
}
func checkRouteTree(routes []sdk.Route) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("route conflict: %v", v)
		}
	}()
	router := gin.New()
	for _, r := range routes {
		router.Handle(r.Method, r.Path, func(*gin.Context) {})
	}
	return nil
}
func Target() string {
	a := runtime.GOARCH
	if a == "386" {
		a = "x86"
	}
	n := "plugin"
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return "bin/" + runtime.GOOS + "_" + a + "/" + n
}

// Each bundle consists of a manifest and one to six known platform binaries.
// It uses ordinary single-disk ZIP Store, bounded per-file extras/comments and
// no archive comment, preamble, trailing bytes, padding or directory members.
var imageName = regexp.MustCompile(`^bin/(linux_(amd64|arm64|x86)/plugin|windows_(amd64|arm64|x86)/plugin\.exe)$`)

const maxMembers = 136
const maxName = 259
const maxExtra = 512
const maxComment = 256
const maxDirectory = maxMembers * (46 + maxName + maxExtra + maxComment)

var le = binary.LittleEndian
var errLayout = errors.New("invalid or unsupported ZIP Store layout")

func extrasOK(b []byte) bool {
	for len(b) > 0 {
		if len(b) < 4 {
			return false
		}
		id, n := le.Uint16(b), int(le.Uint16(b[2:]))
		if id == 1 || n > len(b)-4 {
			return false
		}
		b = b[n+4:]
	}
	return true
}

// Keep the EOCD, central directory and local headers stable between validation
// and archive/zip's reads, even if an external writer mutates the same inode.
type snapshot struct {
	source   io.ReaderAt
	segments []segment
}
type segment struct {
	at   int64
	data []byte
}

func (s snapshot) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errLayout
	}
	n := 0
	for _, v := range s.segments {
		if len(p) == 0 {
			break
		}
		if off >= v.at+int64(len(v.data)) {
			continue
		}
		if off < v.at {
			chunk := min(int64(len(p)), v.at-off)
			k, e := s.source.ReadAt(p[:chunk], off)
			n += k
			if e != nil {
				return n, e
			}
			p = p[k:]
			off += int64(k)
		}
		if len(p) > 0 && off >= v.at {
			k := copy(p, v.data[off-v.at:])
			n += k
			p = p[k:]
			off += int64(k)
		}
	}
	if len(p) > 0 {
		k, e := s.source.ReadAt(p, off)
		return n + k, e
	}
	return n, nil
}
func checkedReader(file *os.File, size int64) (*zip.Reader, error) {
	if size < 22 || size > MaxArchive {
		return nil, errLayout
	}
	end := make([]byte, 22)
	if _, e := file.ReadAt(end, size-22); e != nil {
		return nil, e
	}
	count := int(le.Uint16(end[10:]))
	cdSize := int64(le.Uint32(end[12:]))
	cdOff := int64(le.Uint32(end[16:]))
	if le.Uint32(end) != 0x06054b50 || le.Uint32(end[4:]) != 0 || le.Uint16(end[8:]) != uint16(count) || count < 2 || count > maxMembers || le.Uint16(end[20:]) != 0 || cdSize > maxDirectory || cdSize < 46*int64(count) || cdOff+cdSize != size-22 {
		return nil, errLayout
	}
	dir := make([]byte, cdSize+22)
	if _, e := file.ReadAt(dir[:cdSize], cdOff); e != nil {
		return nil, e
	}
	copy(dir[cdSize:], end)
	reader := snapshot{source: file}
	type span struct{ start, end int64 }
	var spans []span
	b := dir[:cdSize]
	names := map[string]bool{}
	images := 0
	for len(b) > 0 {
		if len(spans) >= count || len(b) < 46 || le.Uint32(b) != 0x02014b50 {
			return nil, errLayout
		}
		flags := le.Uint16(b[8:])
		crc := le.Uint32(b[16:])
		sz := le.Uint32(b[24:])
		off := int64(le.Uint32(b[42:]))
		nl, xl, cl := int(le.Uint16(b[28:])), int(le.Uint16(b[30:])), int(le.Uint16(b[32:]))
		next := 46 + nl + xl + cl
		if nl < 1 || nl > maxName || xl > maxExtra || cl > maxComment || next > len(b) || le.Uint16(b[6:]) > 20 || flags & ^uint16(0x808) != 0 || le.Uint16(b[10:]) != zip.Store || le.Uint16(b[34:]) != 0 || le.Uint32(b[20:]) != sz || sz > maxImage || !extrasOK(b[46+nl:46+nl+xl]) {
			return nil, errLayout
		}
		name := string(b[46 : 46+nl])
		if imageName.MatchString(name) {
			images++
		}
		if names[name] || !validEntryName(name) || sz == 0 || (name == "manifest.json" && sz > 65536) {
			return nil, errLayout
		}
		names[name] = true
		header := make([]byte, 30)
		if off+30 > cdOff {
			return nil, errLayout
		}
		if _, e := file.ReadAt(header, off); e != nil {
			return nil, e
		}
		hxl := int(le.Uint16(header[28:]))
		if le.Uint32(header) != 0x04034b50 || le.Uint16(header[4:]) != le.Uint16(b[6:]) || le.Uint16(header[6:]) != flags || le.Uint16(header[8:]) != zip.Store || int(le.Uint16(header[26:])) != nl || hxl > maxExtra {
			return nil, errLayout
		}
		for _, p := range []struct {
			at    int
			value uint32
		}{{14, crc}, {18, sz}, {22, sz}} {
			v := le.Uint32(header[p.at:])
			if v != p.value && (flags&8 == 0 || v != 0) {
				return nil, errLayout
			}
		}
		variable := make([]byte, nl+hxl)
		dataOff := off + 30 + int64(len(variable))
		dataEnd := dataOff + int64(sz)
		if dataEnd > cdOff {
			return nil, errLayout
		}
		if _, e := file.ReadAt(variable, off+30); e != nil {
			return nil, e
		}
		if string(variable[:nl]) != name || !extrasOK(variable[nl:]) {
			return nil, errLayout
		}
		reader.segments = append(reader.segments, segment{off, append(header, variable...)})
		if flags&8 != 0 {
			d := make([]byte, 16)
			if dataEnd+12 > cdOff {
				return nil, errLayout
			}
			if _, e := file.ReadAt(d, dataEnd); e != nil {
				return nil, e
			}
			delta := 12
			if le.Uint32(d) == 0x08074b50 {
				delta = 16
				if le.Uint32(d[4:]) != crc || le.Uint32(d[8:]) != sz || le.Uint32(d[12:]) != sz {
					return nil, errLayout
				}
			} else if le.Uint32(d) != crc || le.Uint32(d[4:]) != sz || le.Uint32(d[8:]) != sz {
				return nil, errLayout
			}
			reader.segments = append(reader.segments, segment{dataEnd, d[:delta]})
			dataEnd += int64(delta)
		}
		spans = append(spans, span{off, dataEnd})
		b = b[next:]
	}
	if len(spans) != count || !names["manifest.json"] || images == 0 {
		return nil, errLayout
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var pos int64
	for _, v := range spans {
		if v.start != pos {
			return nil, errLayout
		}
		pos = v.end
	}
	if pos != cdOff {
		return nil, errLayout
	}
	reader.segments = append(reader.segments, segment{cdOff, dir})
	sort.Slice(reader.segments, func(i, j int) bool { return reader.segments[i].at < reader.segments[j].at })
	return zip.NewReader(reader, size)
}
func inspect(z *zip.Reader, cs Contracts) (sdk.Manifest, map[string]*zip.File, error) {
	var m sdk.Manifest
	files := map[string]*zip.File{}
	if len(z.File) > 256 {
		return m, nil, errors.New("too many zip entries")
	}
	for _, f := range z.File {
		n := f.Name
		if !fs.ValidPath(n) || strings.ContainsAny(n, "\\:") || !f.Mode().IsRegular() || f.Method != zip.Store || files[n] != nil || f.UncompressedSize64 > maxImage {
			return m, nil, fmt.Errorf("invalid ZIP Store entry: %q", n)
		}
		files[n] = f
	}
	f := files["manifest.json"]
	if f == nil || f.UncompressedSize64 > 65536 {
		return m, nil, errors.New("missing or oversized manifest.json")
	}
	rr, e := f.Open()
	if e != nil {
		return m, nil, e
	}
	defer rr.Close()
	data, e := io.ReadAll(io.LimitReader(rr, 65537))
	if e != nil {
		return m, nil, e
	}
	if e = json.Unmarshal(data, &m); e != nil {
		return m, nil, e
	}
	if e = Validate(m, cs); e != nil {
		return m, nil, e
	}
	if e = presentationEntries(m, files); e != nil {
		return m, nil, e
	}
	return m, files, nil
}
func Scan(file string, cs Contracts) (Archive, error) {
	var a Archive
	h, z, _, e := openBundle(file)
	if e != nil {
		return a, e
	}
	defer h.Close()
	m, files, e := inspect(z, cs)
	if e != nil {
		return a, e
	}
	a = Archive{File: file, Manifest: m}
	if files[Target()] != nil {
		a.Platform = Target()
	}
	return a, nil
}
func openBundle(file string) (*os.File, *zip.Reader, int64, error) {
	st, e := os.Lstat(file)
	if e != nil {
		return nil, nil, 0, e
	}
	if !st.Mode().IsRegular() {
		return nil, nil, 0, errLayout
	}
	h, e := os.Open(file)
	if e != nil {
		return nil, nil, 0, e
	}
	info, e := h.Stat()
	if e != nil {
		h.Close()
		return nil, nil, 0, e
	}
	if !info.Mode().IsRegular() || !os.SameFile(st, info) {
		h.Close()
		return nil, nil, 0, errLayout
	}
	z, e := checkedReader(h, info.Size())
	if e != nil {
		h.Close()
		return nil, nil, 0, e
	}
	return h, z, info.Size(), nil
}
func Digest(r io.Reader) (string, error) {
	h := sha256.New()
	_, e := io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil)), e
}
func (a Archive) Extract(cache string, cs Contracts) (string, string, error) {
	fail := func(e error) (string, string, error) { return "", "", e }
	if a.Platform == "" {
		return fail(fmt.Errorf("bundle lacks %s", Target()))
	}
	h, z, size, e := openBundle(a.File)
	if e != nil {
		return fail(e)
	}
	defer h.Close()
	m, files, e := inspect(z, cs)
	if e != nil {
		return fail(e)
	}
	x, _ := json.Marshal(m)
	y, _ := json.Marshal(a.Manifest)
	if !bytes.Equal(x, y) {
		return fail(errors.New("archive changed; rescan required"))
	}
	f := files[Target()]
	if f == nil {
		return fail(errors.New("missing current platform"))
	}
	sum, e := Digest(io.NewSectionReader(h, 0, size))
	if e != nil {
		return fail(e)
	}
	dir := filepath.Join(cache, sum)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return fail(e)
	}
	dst := filepath.Join(dir, path.Base(Target()))
	r, e := f.Open()
	if e != nil {
		return fail(e)
	}
	defer r.Close()
	if old, e := os.Open(dst); e == nil {
		want, e := Digest(r)
		got, ee := Digest(old)
		old.Close()
		if e != nil || ee != nil || want != got {
			return fail(errors.New("cached executable digest mismatch"))
		}
		return dst, want, nil
	}
	tmp, e := os.CreateTemp(dir, ".image-")
	if e != nil {
		return fail(e)
	}
	name := tmp.Name()
	defer os.Remove(name)
	hash := sha256.New()
	_, e = io.Copy(io.MultiWriter(tmp, hash), r)
	ce := tmp.Close()
	if e != nil {
		return fail(e)
	}
	if ce != nil {
		return fail(ce)
	}
	if e = os.Chmod(name, 0500); e != nil {
		return fail(e)
	}
	if e = os.Rename(name, dst); e != nil {
		return fail(e)
	}
	return dst, hex.EncodeToString(hash.Sum(nil)), nil
}
