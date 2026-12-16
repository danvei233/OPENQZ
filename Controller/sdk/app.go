// Package sdk runs an OPENICE plugin on the host's private process pipe.
package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Manifest struct {
	ProjectURL   string            `json:"project_url,omitempty"`
	License      string            `json:"license,omitempty"`
	Logo         string            `json:"logo,omitempty"`
	ConfigSchema []ConfigField     `json:"config_schema,omitempty"`
	Web          *WebPage          `json:"web,omitempty"`
	WebPages     []WebPage         `json:"web_pages,omitempty"`
	Sidebar      []SidebarEntry    `json:"sidebar,omitempty"`
	Package      string            `json:"package"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Author       string            `json:"author"`
	Description  string            `json:"description"`
	Types        []string          `json:"types"`
	Dependencies map[string]string `json:"dependencies"`
	Routes       []Route           `json:"routes"`
	Functions    []Function        `json:"functions"`
}
type Route struct {
	Docs           *EndpointDocs   `json:"docs,omitempty"`
	Method         string          `json:"method"`
	Path           string          `json:"path"`
	Proto          *ProtoSignature `json:"proto,omitempty"`
	InputLocation  string          `json:"input_location,omitempty"`
	RequiredFields []string        `json:"required_fields,omitempty"`
}
type Function struct {
	Docs   *EndpointDocs   `json:"docs,omitempty"`
	Name   string          `json:"name"`
	Input  string          `json:"input"`
	Output string          `json:"output"`
	Proto  *ProtoSignature `json:"proto,omitempty"`
}
type Request struct {
	Method string      `json:"method"`
	URI    string      `json:"uri"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
}
type Response struct {
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
}
type Peer interface {
	Init(context.Context, func(context.Context, string, json.RawMessage) (any, error)) (Manifest, error)
	HTTP(context.Context, Request) (Response, error)
	Call(context.Context, string, json.RawMessage) (json.RawMessage, error)
}
type Setup func(context.Context, *App) error
type Handler func(context.Context, json.RawMessage) (any, error)
type protoRouteBinding struct {
	signature     ProtoSignature
	inputLocation string
}

type App struct {
	router       *gin.Engine
	db           *gorm.DB
	functions    map[string]Handler
	protoFuncs   map[string]ProtoSignature
	protoRoutes  map[string]protoRouteBinding
	registration sync.Mutex
	sealed       bool
}

// Handle registers a Gin route during Setup.
func (a *App) Handle(method, path string, fn gin.HandlerFunc) error {
	return a.handle(method, path, fn, nil, "")
}

func (a *App) handle(method, path string, fn gin.HandlerFunc, signature *ProtoSignature, inputLocation string) error {
	a.registration.Lock()
	defer a.registration.Unlock()
	if a.sealed {
		return errors.New("route registration has closed")
	}
	if fn == nil {
		return errors.New("route handler required")
	}
	if signature == nil && inputLocation != "" {
		return errors.New("Protobuf route options require a Protobuf signature")
	}
	a.router.Handle(method, path, fn)
	if signature != nil {
		if a.protoRoutes == nil {
			a.protoRoutes = make(map[string]protoRouteBinding)
		}
		a.protoRoutes[method+" "+path] = protoRouteBinding{
			signature:     *signature,
			inputLocation: inputLocation,
		}
	}
	return nil
}

// DB returns the private SQLite database managed by the plugin runtime.
func (a *App) DB() *gorm.DB { return a.db }

// RegisterFunc registers a callable function and its manifest name during Setup.
func (a *App) RegisterFunc(name string, fn Handler) error {
	return a.registerFunc(name, fn, nil)
}

func (a *App) registerFunc(name string, fn Handler, signature *ProtoSignature) error {
	a.registration.Lock()
	defer a.registration.Unlock()
	if a.sealed {
		return errors.New("function registration has closed")
	}
	if name == "" || fn == nil {
		return errors.New("function name and handler required")
	}
	if _, ok := a.functions[name]; ok {
		return fmt.Errorf("duplicate handler: %s", name)
	}
	a.functions[name] = fn
	if signature != nil {
		if a.protoFuncs == nil {
			a.protoFuncs = make(map[string]ProtoSignature)
		}
		a.protoFuncs[name] = *signature
	}
	return nil
}

type callbackKey struct{}
type remoteCallback func(context.Context, string, any, any) error

func remote(ctx context.Context, op string, in, out any) error {
	cb, ok := ctx.Value(callbackKey{}).(remoteCallback)
	if !ok {
		return errors.New("host request context required")
	}
	return cb(ctx, op, in, out)
}
func (a *App) Config(ctx context.Context, out any) error {
	return remote(ctx, "config", struct{}{}, out)
}
func (a *App) Catalog(ctx context.Context) ([]Manifest, error) {
	var list []Manifest
	err := remote(ctx, "catalog", struct{}{}, &list)
	return list, err
}
func (a *App) Log(ctx context.Context, level, message string) error {
	return remote(ctx, "log", map[string]string{"level": level, "message": message}, nil)
}

// Logger sends entries to the host, which associates them with this process.
func (a *App) Logger() Logger { return Logger{app: a} }

type Logger struct{ app *App }

func (l Logger) Debug(ctx context.Context, msg string) error { return l.app.Log(ctx, "debug", msg) }
func (l Logger) Info(ctx context.Context, msg string) error  { return l.app.Log(ctx, "info", msg) }
func (l Logger) Warn(ctx context.Context, msg string) error  { return l.app.Log(ctx, "warn", msg) }
func (l Logger) Error(ctx context.Context, msg string) error { return l.app.Log(ctx, "error", msg) }
func (a *App) Call(ctx context.Context, pkg, name string, in, out any) error {
	return remote(ctx, "call", map[string]any{"package": pkg, "function": name, "input": in}, out)
}

type runtime struct {
	manifest     Manifest
	setup        Setup
	mu           sync.RWMutex
	app          *App
	initializing bool
}

func (r *runtime) init(ctx context.Context) (any, error) {
	r.mu.Lock()
	if r.app != nil || r.initializing {
		r.mu.Unlock()
		return nil, errors.New("plugin already initialized")
	}
	r.initializing = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.initializing = false; r.mu.Unlock() }()
	path := os.Getenv("OPENICE_DB_PATH")
	if path == "" {
		path = os.Getenv("OPENICE_DB")
	}
	if path == "" {
		return nil, errors.New("sandbox database path is missing")
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.New(log.New(os.Stderr, "", log.LstdFlags), logger.Config{SlowThreshold: time.Second, LogLevel: logger.Warn})})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			sqlDB.Close()
		}
	}()
	a := &App{router: gin.New(), db: db, functions: make(map[string]Handler)}
	a.router.Use(gin.RecoveryWithWriter(os.Stderr))
	a.router.GET("/info", func(c *gin.Context) { c.JSON(200, r.manifest) })
	if err := a.RegisterFunc("info", func(context.Context, json.RawMessage) (any, error) { return r.manifest, nil }); err != nil {
		return nil, err
	}
	if r.setup != nil {
		if err := r.setup(ctx, a); err != nil {
			return nil, err
		}
	}
	if err := verify(a, r.manifest); err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.app = a
	r.mu.Unlock()
	ok = true
	return r.manifest, nil
}
func verify(a *App, m Manifest) error {
	a.registration.Lock()
	defer a.registration.Unlock()
	a.sealed = true
	routes := map[string]Route{}
	for _, v := range m.Routes {
		key := v.Method + " " + v.Path
		if err := verifyRouteProto(key, v, a.protoRoutes); err != nil {
			return err
		}
		v.Docs = nil
		if _, exists := routes[key]; exists {
			return fmt.Errorf("duplicate manifest route: %v", v)
		}
		routes[key] = v
	}
	for _, v := range a.router.Routes() {
		key := v.Method + " " + v.Path
		if _, exists := routes[key]; !exists {
			return fmt.Errorf("undeclared route: %s", key)
		}
		delete(routes, key)
	}
	for key := range routes {
		return fmt.Errorf("route handler missing: %s", key)
	}
	fns := map[string]bool{}
	for _, f := range m.Functions {
		if err := verifyProto(f.Name, f.Proto, a.protoFuncs); err != nil {
			return err
		}
		if fns[f.Name] {
			return fmt.Errorf("duplicate manifest function: %s", f.Name)
		}
		fns[f.Name] = true
	}
	for k := range a.functions {
		if !fns[k] {
			return fmt.Errorf("undeclared function: %s", k)
		}
		delete(fns, k)
	}
	for k := range fns {
		return fmt.Errorf("function handler missing: %s", k)
	}
	return nil
}

type callRequest struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (r *runtime) run(ctx context.Context, op string, input json.RawMessage) (any, error) {
	if op == "init" {
		return r.init(ctx)
	}
	r.mu.RLock()
	a := r.app
	r.mu.RUnlock()
	if a == nil {
		return nil, errors.New("initialize plugin first")
	}
	switch op {
	case "call":
		var req callRequest
		if err := json.Unmarshal(input, &req); err != nil {
			return nil, err
		}
		f := a.functions[req.Name]
		if f == nil {
			return nil, fmt.Errorf("unknown function: %s", req.Name)
		}
		return f(ctx, req.Input)
	case "http":
		var req Request
		if err := json.Unmarshal(input, &req); err != nil {
			return nil, err
		}
		u, err := url.ParseRequestURI(req.URI)
		if err != nil || u.IsAbs() || u.Host != "" || len(req.URI) == 0 || req.URI[0] != '/' {
			return nil, errors.New("expected plugin-relative request URI")
		}
		h, err := http.NewRequestWithContext(ctx, req.Method, req.URI, bytes.NewReader(req.Body))
		if err != nil {
			return nil, err
		}
		h.Header = req.Header.Clone()
		if h.Header == nil {
			h.Header = make(http.Header)
		}
		rec := httptest.NewRecorder()
		a.router.ServeHTTP(rec, h)
		return Response{rec.Code, rec.Result().Header, rec.Body.Bytes()}, nil
	default:
		return nil, fmt.Errorf("unknown operation: %s", op)
	}
}
