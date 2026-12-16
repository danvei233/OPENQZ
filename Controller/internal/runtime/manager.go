package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"openqz/controller/internal/bundle"
	"openqz/controller/internal/domain/plugin"
	"openqz/controller/sdk"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const Core = "core"

var ErrMissing = plugin.ErrMissing

type routeView struct {
	sdk.Route
	Enabled bool `json:"enabled"`
}
type View struct {
	LogoDigest  string `json:"logo_digest,omitempty"`
	WebRevision string `json:"web_revision,omitempty"`
	Pinned      bool   `json:"pinned"`
	sdk.Manifest
	ID      uint        `json:"id"`
	Status  string      `json:"status"`
	Enabled bool        `json:"enabled"`
	Error   string      `json:"error,omitempty"`
	Routes  []routeView `json:"routes"`
}
type active struct {
	proc          Process
	ctx           context.Context
	cancel        context.CancelFunc
	router        *gin.Engine
	archiveDigest string
	web           map[string][]byte
}
type entry struct {
	builtin        bool
	bundledLogo    string
	archive        bundle.Archive
	record         Record
	off            map[string]bool
	active         *active
	status, reason string
}
type Manager struct {
	Root     string
	store    Store
	launcher Launcher
	logos    LogoStore
	Log      *Log
	cs       bundle.Contracts
	mu       sync.RWMutex
	op       sync.Mutex
	items    map[string]*entry
	ctx      context.Context
	cancel   context.CancelFunc
	guest    guestBridge
}

var CoreManifest = sdk.Manifest{
	Package: Core, Name: "OpenQZ Controller", Version: "0.1.0", Author: "OpenQZ",
	Description: "宿主机控制器插件运行时", Types: []string{"plugin"}, Dependencies: map[string]string{},
	Functions: []sdk.Function{{Name: "info", Input: "{}", Output: "Manifest"}},
	Routes: []sdk.Route{
		{Method: "GET", Path: "/info"},
	},
}

func New(root string, contracts bundle.Contracts, store Store, launcher Launcher, log *Log, logos ...LogoStore) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	var cache LogoStore
	if len(logos) > 0 {
		cache = logos[0]
	}
	return &Manager{
		logos: cache,
		Root:  root, cs: contracts, store: store, launcher: launcher, Log: log,
		ctx: ctx, cancel: cancel, items: map[string]*entry{
			Core: {archive: bundle.Archive{Manifest: CoreManifest}, record: Record{Enabled: true, Config: "{}"}, off: map[string]bool{}, status: "running"},
		},
	}
}
func (m *Manager) Scan() error {
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.ctx.Err(); e != nil {
		return e
	}
	files, e := filepath.Glob(filepath.Join(m.Root, "plugin", "*.zip"))
	if e != nil {
		return e
	}
	found := map[string]bundle.Archive{}
	dups := map[string]bool{}
	logoKeys := map[string]string{}
	for _, f := range files {
		if e = m.ctx.Err(); e != nil {
			return e
		}
		a, e := bundle.Scan(f, m.cs)
		if e != nil {
			m.Log.Write(Core, "warn", filepath.Base(f)+": "+e.Error())
			continue
		}
		p := a.Manifest.Package
		if _, ok := found[p]; ok {
			dups[p] = true
		}
		if m.logos != nil && a.Manifest.Logo != "" && a.Manifest.Logo != "runtime" {
			b, err := a.BundledLogo()
			if err == nil {
				logoKeys[p], err = m.logos.Put(b)
			}
			if err != nil {
				m.Log.Write(Core, "warn", p+" logo: "+err.Error())
			}
		}
		found[p] = a
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for p, v := range m.items {
		if p != Core && v.active == nil {
			if _, ok := found[p]; !ok {
				delete(m.items, p)
			}
		}
	}
	for p, a := range found {
		v := m.items[p]
		if v != nil && v.active != nil {
			continue
		}
		r, e := m.store.LoadOrCreate(m.ctx, Record{Package: p, Config: "{}", Switches: "{}"})
		if e != nil {
			return e
		}
		off := map[string]bool{}
		if e = json.Unmarshal([]byte(r.Switches), &off); e != nil {
			return e
		}
		v = &entry{archive: a, record: r, off: off, status: "disabled", bundledLogo: logoKeys[p]}
		if dups[p] {
			v.status = "invalid"
			v.reason = "multiple bundles declare " + p
		}
		m.items[p] = v
	}
	return nil
}
func view(v *entry) View {
	o := View{Pinned: v.record.Pinned, LogoDigest: v.logoKey(), Manifest: v.archive.Manifest, ID: v.record.ID, Status: v.status, Error: v.reason, Enabled: v.record.Enabled, Routes: []routeView{}}
	if v.active != nil && v.record.Enabled && len(v.active.web) > 0 {
		o.WebRevision = v.active.archiveDigest
	}
	for _, r := range v.archive.Manifest.Routes {
		o.Routes = append(o.Routes, routeView{r, !v.off[r.Method+" "+r.Path]})
	}
	return o
}
func (m *Manager) Catalog() []View {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.catalogLocked()
}

func (m *Manager) catalogLocked() []View {
	out := make([]View, 0, len(m.items))
	for _, v := range m.items {
		out = append(out, view(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (m *Manager) Get(p string) (View, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if v := m.items[p]; v != nil {
		return view(v), nil
	}
	return View{}, ErrMissing
}
func (m *Manager) plan(p string, restore bool) ([]*entry, error) {
	graph := make(map[string]plugin.Node, len(m.items))
	var running, enabled []string
	for name, v := range m.items {
		n := plugin.Node{Version: v.archive.Manifest.Version, Dependencies: v.archive.Manifest.Dependencies, Running: v.active != nil || name == Core}
		for _, kind := range v.archive.Manifest.Types {
			if contract, ok := m.cs[kind]; ok && contract.Unique() {
				n.Contracts = append(n.Contracts, kind)
			}
		}
		if v.status == "invalid" {
			n.InvalidReason = v.reason
		} else if n.Running {
			running = append(running, name)
		} else if v.record.Enabled && !restore {
			enabled = append(enabled, name)
		}
		graph[name] = n
	}
	names, err := plugin.StartOrder(p, graph)
	if err != nil {
		return nil, err
	}
	sort.Strings(running)
	sort.Slice(enabled, func(i, j int) bool { return m.items[enabled[i]].record.ID < m.items[enabled[j]].record.ID })
	if err := plugin.CheckExclusive(names, append(running, enabled...), graph); err != nil {
		return nil, err
	}
	order := make([]*entry, 0, len(names))
	for _, name := range names {
		order = append(order, m.items[name])
	}
	return order, nil
}
func canonical(m sdk.Manifest) string {
	m.Routes = append([]sdk.Route{}, m.Routes...)
	m.Functions = append([]sdk.Function{}, m.Functions...)
	m.Types = append([]string{}, m.Types...)
	if m.Dependencies == nil {
		m.Dependencies = map[string]string{}
	}
	sort.Strings(m.Types)
	sort.Slice(m.Routes, func(i, j int) bool {
		return m.Routes[i].Method+" "+m.Routes[i].Path < m.Routes[j].Method+" "+m.Routes[j].Path
	})
	sort.Slice(m.Functions, func(i, j int) bool { return m.Functions[i].Name < m.Functions[j].Name })
	b, _ := json.Marshal(m)
	return string(b)
}
func (m *Manager) Enable(p string) error {
	return m.enable(p, false)
}
func (m *Manager) enable(p string, restore bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.RLock()
	if e := m.ctx.Err(); e != nil {
		m.mu.RUnlock()
		return e
	}
	order, e := m.plan(p, restore)
	m.mu.RUnlock()
	if e != nil {
		var conflict *plugin.ContractConflict
		if errors.As(e, &conflict) {
			if restore {
				m.blockRestore(p, conflict)
			}
			return e
		}
		m.fail(p, e)
		return e
	}
	var started []*entry
	rollback := func(e error) error {
		for i := len(started) - 1; i >= 0; i-- {
			m.stop(started[i], "disabled", "")
		}
		m.fail(p, e)
		return e
	}
	for _, v := range order {
		if e = m.ctx.Err(); e != nil {
			return rollback(e)
		}
		if e = m.start(v, restore); e != nil {
			m.fail(v.record.Package, e)
			return rollback(e)
		}
		started = append(started, v)
	}
	e = m.store.Transaction(m.ctx, func(tx StateTx) error {
		for _, v := range started {
			if e := tx.Enable(v.record.ID, v.active.archiveDigest); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return rollback(e)
	}
	m.mu.Lock()
	for _, v := range started {
		v.record.Enabled = true
		v.record.ApprovedArchive = v.active.archiveDigest
	}
	m.mu.Unlock()
	return nil
}
func (m *Manager) fail(p string, e error) {
	m.mu.Lock()
	if v := m.items[p]; v != nil && v.status != "invalid" {
		v.status = "error"
		v.reason = e.Error()
	}
	m.mu.Unlock()
	m.Log.Write(Core, "error", p+": "+e.Error())
}
func (m *Manager) start(v *entry, restore bool) (err error) {
	manifest := v.archive.Manifest
	p := manifest.Package
	router := gin.New()
	router.RedirectFixedPath = false
	router.RedirectTrailingSlash = false
	func() {
		defer func() {
			if x := recover(); x != nil {
				err = fmt.Errorf("route conflict: %v", x)
			}
		}()
		for _, r := range manifest.Routes {
			r := r
			router.Handle(r.Method, r.Path, func(c *gin.Context) { m.forward(c, p, r) })
		}
	}()
	if err != nil {
		return err
	}
	image, e := m.launcher.Prepare(v.archive, filepath.Join(m.Root, "data/cache"), m.cs)
	if e != nil {
		return e
	}
	if restore && (!v.record.Enabled || v.record.ApprovedArchive != image.ArchiveSHA256) {
		return fmt.Errorf("%s: archive changed; enable explicitly to approve this version", p)
	}
	web, e := v.archive.LoadWeb(m.cs, image.ArchiveSHA256)
	if e != nil {
		return e
	}
	var logoMu sync.Mutex
	var logoKey string
	acceptingLogo := true
	proc, actual, e := m.launcher.Launch(m.ctx, LaunchRequest{Package: p, DataDir: filepath.Join(m.Root, "data/db", p), Image: image, Stderr: pluginStderr{m.Log, p}}, func(ctx context.Context, op string, body json.RawMessage) (any, error) {
		if op == "logo" {
			logoMu.Lock()
			defer logoMu.Unlock()
			if !acceptingLogo || manifest.Logo != "runtime" || m.logos == nil {
				return nil, errors.New("declare a runtime logo and submit it during Setup")
			}
			if logoKey != "" {
				return nil, errors.New("logo already submitted for this registration")
			}
			var raw []byte
			if e := json.Unmarshal(body, &raw); e != nil {
				return nil, e
			}
			var e error
			logoKey, e = m.logos.Put(raw)
			return nil, e
		}
		return m.callback(ctx, p, op, body)
	})
	logoMu.Lock()
	acceptingLogo = false
	logoMu.Unlock()
	if e != nil {
		return e
	}
	if canonical(actual) != canonical(manifest) {
		proc.Close()
		return errors.New("registration differs from manifest")
	}
	if logoKey != "" && logoKey != v.record.LogoDigest {
		if e = m.store.SetLogo(m.ctx, v.record.ID, logoKey); e != nil {
			proc.Close()
			return e
		}
	}
	life, end := context.WithCancel(m.ctx)
	a := &active{proc: proc, ctx: life, cancel: end, router: router, archiveDigest: image.ArchiveSHA256, web: web}
	m.mu.Lock()
	if logoKey != "" {
		v.record.LogoDigest = logoKey
	}
	v.active = a
	v.status = "running"
	v.reason = ""
	m.mu.Unlock()
	m.Log.Write(p, "info", "plugin started")
	go func() {
		e := proc.Wait()
		m.op.Lock()
		defer m.op.Unlock()
		if m.ctx.Err() != nil {
			return
		}
		m.mu.RLock()
		still := v.active == a
		m.mu.RUnlock()
		if still {
			why := fmt.Sprintf("plugin process exited: %v", e)
			for _, dep := range m.users(p) {
				m.stop(dep, "blocked", "dependency offline: "+p)
			}
			m.stop(v, "error", why)
			m.Log.Write(p, "error", why)
		}
	}()
	return nil
}
func (m *Manager) stop(v *entry, status, why string) {
	m.mu.Lock()
	a := v.active
	v.active = nil
	v.status = status
	v.reason = why
	m.mu.Unlock()
	if a != nil {
		a.cancel()
		a.proc.Close()
		m.Log.Write(v.record.Package, "info", "plugin stopped")
	}
}
func (m *Manager) users(p string) []*entry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := map[string]bool{p: true}
	var out []*entry
	var walk func(string)
	walk = func(p string) {
		for name, v := range m.items {
			if _, ok := v.archive.Manifest.Dependencies[p]; ok && !seen[name] && (v.active != nil || v.record.Enabled) {
				seen[name] = true
				walk(name)
				out = append(out, v)
			}
		}
	}
	walk(p)
	return out
}
func (m *Manager) Disable(p string, cascade bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.ctx.Err(); e != nil {
		return e
	}
	v := m.items[p]
	if v == nil {
		return ErrMissing
	}
	if p == Core || v.builtin {
		return errors.New("内建宿主服务随控制器启动和关闭")
	}
	users := m.users(p)
	if len(users) > 0 && !cascade {
		names := []string{}
		for _, u := range users {
			names = append(names, u.record.Package)
		}
		return fmt.Errorf("active dependents: %s", strings.Join(names, ", "))
	}
	all := append(users, v)
	e := m.store.Transaction(m.ctx, func(tx StateTx) error {
		for _, u := range all {
			if e := tx.Disable(u.record.ID); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return e
	}
	for _, u := range all {
		m.mu.Lock()
		u.record.Enabled = false
		m.mu.Unlock()
		m.stop(u, "disabled", "")
	}
	return nil
}
func (m *Manager) Restore() {
	for _, v := range m.Catalog() {
		if m.ctx.Err() != nil {
			return
		}
		if v.Enabled && v.Package != Core {
			_ = m.enable(v.Package, true)
		}
	}
}

// Cancel interrupts plugin handshakes, calls and process lifetimes even when
// another lifecycle operation is holding op. Close then joins cleanup.
func (m *Manager) Cancel() { m.cancel() }
func (m *Manager) Close() {
	m.Cancel()
	m.op.Lock()
	defer m.op.Unlock()
	for _, v := range m.items {
		if v.active != nil {
			m.stop(v, "stopped", "")
		}
	}
}
func (m *Manager) Config(p string) (json.RawMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v := m.items[p]
	if v == nil {
		return nil, ErrMissing
	}
	return plugin.ApplyConfig(v.archive.Manifest.ConfigSchema, []byte(v.record.Config), false)
}
func (m *Manager) SetConfig(p string, b json.RawMessage) error {
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.ctx.Err(); e != nil {
		return e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.items[p]
	if v == nil {
		return ErrMissing
	}
	if p == Core {
		return errors.New("configure core using serve flags")
	}
	normalized, err := plugin.ApplyConfig(v.archive.Manifest.ConfigSchema, b, true)
	if err != nil {
		return err
	}
	if e := m.store.SetConfig(m.ctx, v.record.ID, string(normalized)); e != nil {
		return e
	}
	v.record.Config = string(normalized)
	return nil
}
func (m *Manager) SetRoute(p, method, path string, on bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.ctx.Err(); e != nil {
		return e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.items[p]
	if v == nil {
		return ErrMissing
	}
	if p == Core {
		return errors.New("core management routes are permanent")
	}
	for _, r := range v.archive.Manifest.Routes {
		if r.Method == method && r.Path == path {
			k := method + " " + path
			next := map[string]bool{}
			for k, v := range v.off {
				next[k] = v
			}
			if on {
				delete(next, k)
			} else {
				next[k] = true
			}
			b, _ := json.Marshal(next)
			if e := m.store.SetSwitches(m.ctx, v.record.ID, string(b)); e != nil {
				return e
			}
			v.off = next
			return nil
		}
	}
	return errors.New("unknown route")
}
func (m *Manager) callback(ctx context.Context, p, op string, b json.RawMessage) (any, error) {
	switch op {
	case "catalog":
		return m.Catalog(), nil
	case "config":
		return m.Config(p)
	case "log":
		var l struct{ Level, Message string }
		if e := json.Unmarshal(b, &l); e != nil {
			return nil, e
		}
		m.Log.Write(p, l.Level, l.Message)
		return map[string]bool{"ok": true}, nil
	case "guest":
		return m.guestCallback(ctx, p, b)
	case "call":
		var q struct {
			Package, Function string
			Input             json.RawMessage
			Proto             *sdk.ProtoSignature
		}
		if e := json.Unmarshal(b, &q); e != nil {
			return nil, e
		}
		m.mu.RLock()
		src := m.items[p]
		dst := m.items[q.Package]
		if src == nil || dst == nil {
			m.mu.RUnlock()
			return nil, ErrMissing
		}
		_, allowed := src.archive.Manifest.Dependencies[q.Package]
		function, known := findFunction(dst.archive.Manifest, q.Function)
		a := dst.active
		method := m.cs.ProtoMethod(dst.archive.Manifest.Types, function.Proto)
		m.mu.RUnlock()
		if q.Proto != nil && (function.Proto == nil || *function.Proto != *q.Proto) {
			return nil, errors.New("caller Protobuf signature differs from the provider")
		}
		if allowed && q.Package == Core && q.Function == "info" {
			return CoreManifest, nil
		}
		if !allowed || !known || a == nil {
			return nil, errors.New("dependency function unavailable or undeclared")
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return m.invokeFunction(ctx, q.Package, a.proc, function, method, q.Input)
	default:
		return nil, errors.New("unknown host operation")
	}
}
func (m *Manager) Serve(p string, w http.ResponseWriter, r *http.Request) {
	m.mu.RLock()
	v := m.items[p]
	var a *active
	if v != nil {
		a = v.active
	}
	m.mu.RUnlock()
	if v == nil {
		http.NotFound(w, r)
		return
	}
	if p == Core && r.Method == "GET" && r.URL.Path == "/info" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(CoreManifest)
		return
	}
	if a == nil {
		http.Error(w, "plugin offline", 503)
		return
	}
	a.router.ServeHTTP(w, r)
}
func (m *Manager) forward(c *gin.Context, p string, r sdk.Route) {
	alias, viaContract := c.Request.Context().Value(contractRequestKey{}).(contractRequest)
	if viaContract && !slices.ContainsFunc(alias.contract.Routes, func(route sdk.Route) bool {
		return route.Method == r.Method && route.Path == r.Path
	}) {
		c.AbortWithStatus(404)
		return
	}
	m.mu.RLock()
	v := m.items[p]
	if v == nil {
		m.mu.RUnlock()
		c.AbortWithStatus(404)
		return
	}
	a := v.active
	off := v.off[r.Method+" "+r.Path]
	method := m.cs.ProtoMethod(v.archive.Manifest.Types, r.Proto)
	if r.Proto != nil {
		if policy, found := m.cs.ProtoRoute(v.archive.Manifest.Types, r.Method, r.Path); found {
			r.RequiredFields = policy.RequiredFields
		}
	}
	m.mu.RUnlock()
	if off || a == nil || viaContract && a != alias.active {
		c.AbortWithStatus(503)
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
	if e != nil {
		c.AbortWithStatus(413)
		return
	}
	if r.Proto != nil {
		location := r.InputLocation
		if location == "" {
			location = "body"
		}
		if location == "query" {
			if !validProtoQueryRequest(c, method, r.RequiredFields, b) {
				return
			}
		} else if !validProtoRequest(c, method, r.RequiredFields, b) {
			return
		}
	}
	hdr := c.Request.Header.Clone()
	for _, n := range []string{"Apikey", "Authorization", "Cookie", "X-Openice-Session", "Proxy-Authorization", "Connection", "Transfer-Encoding", "Upgrade", "Forwarded", "X-Forwarded-For", "Origin", "Referer"} {
		hdr.Del(n)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	res, e := a.proc.HTTP(ctx, sdk.Request{Method: r.Method, URI: c.Request.URL.RequestURI(), Header: hdr, Body: b})
	if e != nil || res.Status < 200 || res.Status > 599 {
		c.JSON(502, gin.H{"error": "plugin request failed"})
		return
	}
	if r.Proto != nil && res.Status < 300 && !m.validProtoReply(p, method, res) {
		c.JSON(502, gin.H{"error": "plugin response violates the Protobuf contract"})
		return
	}
	for _, n := range []string{"Content-Type", "Content-Language", "Content-Disposition", "Cache-Control", "ETag", "Last-Modified"} {
		for _, v := range res.Header.Values(n) {
			if !strings.ContainsAny(v, "\r\n") {
				c.Writer.Header().Add(n, v)
			}
		}
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Status(res.Status)
	_, _ = c.Writer.Write(res.Body)
}
