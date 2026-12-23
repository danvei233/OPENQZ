package hostdesktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
)

type simulatedHost struct {
	mu     sync.Mutex
	status Binding
	claim  chan struct{}
}

func (h *simulatedHost) Inspect() (Binding, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status, nil
}

func (h *simulatedHost) Pair(ctx context.Context, origin string, show func(hostwire.Pairing)) error {
	show(hostwire.Pairing{Code: "012345", Token: "sensitive", ExpiresAt: time.Now().Add(5 * time.Minute)})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.claim:
		h.mu.Lock()
		h.status = Binding{HostID: 7, Origin: origin}
		h.mu.Unlock()
		return nil
	}
}

func (h *simulatedHost) Resume(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status.Running = true
	h.status.Ready = true
	return nil
}

func (h *simulatedHost) Unbind(context.Context, bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status = Binding{}
	return nil
}
func (h *simulatedHost) Uninstall() error { return nil }

func (h *simulatedHost) PanelIndex(context.Context) ([]byte, error) {
	return []byte(`<html><head><script src="./assets/new.js"></script></head></html>`), nil
}

func TestDesktopReloadUsesUpdatedServiceAssets(t *testing.T) {
	h := &simulatedHost{status: Binding{HostID: 7, Running: true, Ready: true}}
	app := New(t.Context(), h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/assets/new.js" {
			w.Write([]byte("updated application"))
		} else {
			http.NotFound(w, r)
		}
	}))
	page := call(app, "GET", "/", "", "").Body.String()
	if !strings.Contains(page, `name="openqz-desktop"`) || !strings.Contains(page, `src="/panel/assets/new.js"`) {
		t.Fatal("did not get the upgraded desktop panel from the controller")
	}
	if js := call(app, "GET", "/panel/assets/new.js", "", "").Body.String(); js != "updated application" {
		t.Fatal("updated panel bundle is unavailable")
	}
	h.Unbind(t.Context(), false)
	if strings.Contains(call(app, "GET", "/", "", "").Body.String(), "new.js") {
		t.Fatal("pairing screen must not depend on the controller service")
	}
}

func call(handler http.Handler, method, url, origin, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://wails.localhost"+url, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestDesktopLifecycle(t *testing.T) {
	h := &simulatedHost{claim: make(chan struct{})}
	app := New(t.Context(), h, http.NotFoundHandler())
	post := func(route string, want int) {
		t.Helper()
		w := call(app, "POST", route, "http://wails.localhost", `{"origin":"https://panel.test"}`)
		if w.Code != want {
			t.Fatalf("%s: %d %s", route, w.Code, w.Body)
		}
	}
	wait := func(expected string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			w := call(app, "GET", "/state", "", "")
			if w.Code != 200 || strings.Contains(w.Body.String(), "sensitive") {
				t.Fatalf("invalid state: %s", w.Body)
			}
			if strings.Contains(w.Body.String(), expected) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("want %s, last: %s", expected, w.Body)
			}
			time.Sleep(time.Millisecond * 5)
		}
	}
	wait(`"hostId":0`)
	post("/pair", 202)
	wait(`"code":"012345"`)
	post("/pair", 409)
	post("/cancel", 202)
	wait(`"busy":""`)
	post("/pair", 202)
	close(h.claim)
	wait(`"running":true`)
	post("/pair", 409)
	// Simulate reopening the app after an MSI upgrade, then a master kick.
	h.mu.Lock()
	h.status.Running = false
	h.mu.Unlock()
	app = New(t.Context(), h, http.NotFoundHandler())
	wait(`"running":true`)
	h.Unbind(t.Context(), false)
	wait(`"hostId":0`)
	post("/pair", 202)
	wait(`"running":true`)
	post("/unbind", 202)
	wait(`"hostId":0`)
}

func TestPanelIsolation(t *testing.T) {
	h := &simulatedHost{status: Binding{HostID: 7, Running: true}}
	app := New(t.Context(), h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.Header.Get("X-OpenQZ-Panel-Prefix") + " " + r.URL.Path))
	}))
	for _, route := range []string{"/unbind", "/uninstall", "/panel/api/v1/status", "/panel/assets/foo/../api/v1/status"} {
		for _, origin := range []string{"null", "https://outside.test", ""} {
			if w := call(app, "POST", route, origin, "{}"); w.Code < 400 {
				t.Errorf("accepted %s from %q", route, origin)
			}
		}
	}
	key := struct{ Key string }{}
	resp := call(app, "GET", "/panel/asset-key", "", "")
	if err := json.Unmarshal(resp.Body.Bytes(), &key); err != nil || key.Key == "" {
		t.Fatal("asset key unavailable")
	}
	prefix := "/panel/assets/" + key.Key
	for route, want := range map[string]string{
		"/panel/api/v1/status":                 "/panel /api/v1/status",
		prefix + "/plugin-ui/core/1/page.html": prefix + " /plugin-ui/core/1/page.html",
	} {
		if w := call(app, "GET", route, "", ""); w.Body.String() != want {
			t.Errorf("%s: %s", route, w.Body)
		}
	}
	for _, route := range []string{"/panel/plugin-ui/foo", "/panel/integrations/ikuai/", prefix + "/api/v1/status", prefix + "/plugin-ui/../../unbind", "/state"} {
		if w := call(app, "GET", route, "null", ""); w.Code < 400 {
			t.Errorf("exposed %s to sandbox", route)
		}
	}
}
