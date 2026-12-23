// Package hostdesktop is the local administrative shell for the managed
// Hyper-V service. It runs inside WebView2, without a TCP listener.
package hostdesktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"openqz/controller/internal/hostcontrol"
	"openqz/controller/panelweb"
	hostwire "openqz/host-protocol"
)

const origin = "http://wails.localhost"

type Binding struct {
	HostID  int64  `json:"hostId"`
	Origin  string `json:"origin"`
	Running bool   `json:"running"`
	Ready   bool   `json:"ready"`
}

type machine interface {
	Inspect() (Binding, error)
	PanelIndex(context.Context) ([]byte, error)
	Pair(context.Context, string, func(hostwire.Pairing)) error
	Resume(context.Context) error
	Unbind(context.Context, bool) error
	Uninstall() error
}

type progress struct {
	Busy     string `json:"busy"`
	Code     string `json:"code,omitempty"`
	Deadline int64  `json:"deadline,omitempty"`
	Error    string `json:"error,omitempty"`
	Failed   string `json:"failed,omitempty"`
}

type app struct {
	ctx    context.Context
	host   machine
	panel  http.Handler
	assets http.Handler
	key    string
	mu     sync.Mutex
	progress
	cancel context.CancelFunc
}

func New(ctx context.Context, host machine, panel http.Handler) http.Handler {
	var key [32]byte
	rand.Read(key[:])
	a := &app{ctx: ctx, host: host, panel: panel, assets: http.FileServerFS(panelweb.Assets()), key: hex.EncodeToString(key[:])}
	if state, err := host.Inspect(); err == nil && state.HostID > 0 && !state.Running {
		a.start("resume", host.Resume)
	}
	return a
}

// Caller serializes starts. Commands outlive the WebView request, so a
// five-minute claim does not block polling, cancellation or window close.
func (a *app) start(action string, run func(context.Context) error) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancel = cancel
	a.progress = progress{Busy: action}
	go func() {
		defer cancel()
		err := run(ctx)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		a.progress = progress{}
		if err != nil && !errors.Is(err, context.Canceled) {
			a.Failed = action
			a.Error = err.Error()
			if action == "pair" && errors.Is(err, context.DeadlineExceeded) {
				a.Error = "配对超时，请检查主控连接后重新生成配对码。"
			}
		}
	}()
}

func (a *app) pair(ctx context.Context, address string) error {
	err := a.host.Pair(ctx, address, func(p hostwire.Pairing) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.Code = p.Code
		a.Deadline = p.ExpiresAt.UnixMilli()
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.progress = progress{Busy: "resume"}
	a.mu.Unlock()
	return a.host.Resume(a.ctx)
}

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	p := r.URL.Path
	from := r.Header.Get("Origin")
	read := r.Method == http.MethodGet
	if r.Host != "wails.localhost" || path.Clean(p) != strings.TrimSuffix(p, "/") && p != "/" || strings.Contains(p, `\`) {
		http.Error(w, "无效的本机地址", 403)
		return
	}
	if strings.HasPrefix(p, "/panel/") {
		a.servePanel(w, r)
		return
	}
	if from != origin && !(read && from == "") {
		http.Error(w, "仅允许本机窗口操作", 403)
		return
	}
	if read && (p == "/" || p == "/index.html") {
		page, err := a.index(r.Context())
		if err != nil {
			http.Error(w, "本机控制台资源缺失，请修复安装。", 500)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(bytes.Replace(page, []byte("<head>"), []byte(`<head><meta name="openqz-desktop" content="local">`), 1))
		return
	}
	if read && (strings.HasPrefix(p, "/assets/") || p == "/ice.svg") {
		a.assets.ServeHTTP(w, r)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	state, err := a.host.Inspect()
	if read && p == "/state" {
		v := struct {
			Binding
			progress
		}{state, a.progress}
		if err != nil && v.Busy == "" {
			v.Error = err.Error()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
		return
	}
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
		http.NotFound(w, r)
		return
	}
	switch {
	case p == "/cancel" && a.Busy == "pair":
		a.cancel()
	case a.Busy != "":
		http.Error(w, "请等待当前操作完成", 409)
		return
	case p == "/dismiss" && a.Failed != "":
		a.progress = progress{}
	case p == "/uninstall":
		a.start("uninstall", func(context.Context) error { return a.host.Uninstall() })
	case err != nil:
		http.Error(w, err.Error(), 409)
		return
	case p == "/pair" && state.HostID == 0:
		var input struct {
			Origin string `json:"origin"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil {
			http.Error(w, "请填写主控地址", 400)
			return
		}
		client, err := hostcontrol.New(input.Origin)
		if err != nil {
			http.Error(w, "请输入 HTTPS 主控地址，例如 https://panel.example.com，地址中请省略路径。", 400)
			return
		}
		a.start("pair", func(ctx context.Context) error { return a.pair(ctx, client.Origin()) })
	case p == "/resume" && state.HostID > 0 && !state.Running:
		a.start("resume", a.host.Resume)
	case (p == "/unbind" || p == "/forget" && a.Failed == "unbind") && state.HostID > 0:
		a.start(strings.TrimPrefix(p, "/"), func(ctx context.Context) error { return a.host.Unbind(ctx, p == "/forget") })
	default:
		http.Error(w, "绑定状态已变化，请重试", 409)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// The MSI launcher outlives controller updates. Use the running service's
// matching index and hashed assets, but keep pairing available offline.
func (a *app) index(ctx context.Context) ([]byte, error) {
	a.mu.Lock()
	state, err := a.host.Inspect()
	a.mu.Unlock()
	if err == nil && state.HostID > 0 && state.Ready {
		page, err := a.host.PanelIndex(ctx)
		if err == nil && bytes.Contains(page, []byte("<head>")) && bytes.Contains(page, []byte("./assets/")) {
			return bytes.ReplaceAll(page, []byte("./assets/"), []byte("/panel/assets/")), nil
		}
	}
	return fs.ReadFile(panelweb.Assets(), "index.html")
}

// Sandboxed plugin frames have opaque origins. Only their specific assets
// and the embedded router may use the per-window asset credential.
func (a *app) servePanel(w http.ResponseWriter, r *http.Request) {
	prefix := "/panel"
	p := strings.TrimPrefix(r.URL.Path, prefix)
	from := r.Header.Get("Origin")
	read := r.Method == "GET"
	if rest, ok := strings.CutPrefix(p, "/assets/"+a.key+"/"); ok {
		prefix += "/assets/" + a.key
		p = "/" + rest
		router := strings.HasPrefix(p, "/integrations/ikuai/")
		if !(read && strings.HasPrefix(p, "/plugin-ui/") || router) || (from != "null" && from != origin && !(read && from == "")) {
			http.Error(w, "无效的插件访问", 403)
			return
		}
		if router {
			w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-downloads")
			w.Header().Set("Access-Control-Allow-Origin", "null")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Requested-With")
			if r.Method == "OPTIONS" {
				w.WriteHeader(204)
				return
			}
		}
	} else if (from != origin && !(read && from == "")) || strings.HasPrefix(p, "/plugin-ui/") || strings.HasPrefix(p, "/integrations/") {
		http.Error(w, "请从本机控制台打开", 403)
		return
	} else if p == "/asset-key" && read {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"key": a.key})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	req := r.Clone(ctx)
	req.URL.Path, req.URL.RawPath = p, ""
	req.Header.Set("X-OpenQZ-Panel-Origin", origin)
	req.Header.Set("X-OpenQZ-Panel-Prefix", prefix)
	a.panel.ServeHTTP(w, req)
}
