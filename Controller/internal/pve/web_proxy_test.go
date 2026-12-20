package pve

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"openqz/controller/internal/panel"
)

type webTransportFunc func(*http.Request) (*http.Response, error)

func (fn webTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestPVEWebIsolatedLoginAndAPI(t *testing.T) {
	prefix := "/host-console/19/assets/" + strings.Repeat("a", 64)
	const origin = "https://master.test"
	calls := 0
	proxy := webProxy{webTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Scheme != "https" || req.URL.Host != "127.0.0.1:8006" || req.Header.Get("Authorization") != "" || strings.Contains(req.Header.Get("Referer"), prefix) {
			t.Fatalf("unsafe destination or headers: %v", req)
		}
		res := &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}
		res.Header.Set("Set-Cookie", "untrusted=1; Path=/")
		switch req.URL.Path {
		case "/":
			if req.Header.Get("Cookie") != "" {
				t.Fatal("login ticket sent to a non-API request")
			}
			res.Header.Set("Content-Type", "text/html; charset=utf-8")
			res.Body = io.NopCloser(strings.NewReader(`<!DOCTYPE html><html><HEAD><script src="/pve2/ext.js?v=4"></script></HEAD><body></body></html>`))
		case "/api2/extjs/nodes/pve/qemu/100/config":
			body, _ := io.ReadAll(req.Body)
			if req.Method != "PUT" || req.Header.Get("Cookie") != "PVEAuthCookie=PVE%3Atest" || req.Header.Get("CSRFPreventionToken") != "csrf-fixture" || string(body) != "cores=4" || req.URL.RawQuery != "test=1" {
				t.Fatalf("incorrect PVE API proxy request: %v %s", req, body)
			}
			res.Header.Set("Content-Type", "application/json")
			res.Body = io.NopCloser(strings.NewReader(`{"success":1}`))
		case "/redirect":
			res.StatusCode = 307
			res.Header.Set("Location", "https://other.test/")
		default:
			t.Fatalf("unexpected upstream: %s", req.URL)
		}
		return res, nil
	})}
	server := (&panel.Server{PVEUI: proxy}).TrustedEngine(nil)
	call := func(req panel.Request) panel.Response {
		t.Helper()
		req.Origin = origin
		raw, _ := json.Marshal(req)
		got, err := panel.Serve(context.Background(), server, raw)
		var result panel.Response
		if err != nil || json.Unmarshal(got, &result) != nil {
			t.Fatalf("bridge: %s, %v", got, err)
		}
		if result.Header.Get("Set-Cookie") != "" || result.Header.Get("Location") != "" {
			t.Fatal("upstream cookie/redirect leaked")
		}
		return result
	}
	req := panel.Request{Method: "GET", Path: "/integrations/pve/", Prefix: prefix, PVETicket: "PVE%3Atest"}
	page := call(req)
	policy := page.Header.Get("Content-Security-Policy")
	if page.Status != 200 || !bytes.Contains(page.Body, []byte(origin+prefix+"/integrations/pve/pve2/ext.js?v=4")) || !bytes.Contains(page.Body, []byte("PVEAuthCookie")) ||
		!strings.Contains(policy, "sandbox allow-scripts") || strings.Contains(policy, "allow-same-origin") {
		t.Fatalf("unsafe or incomplete PVE frame: %d %s", page.Status, policy)
	}
	req.Path = "/integrations/pve/redirect"
	if call(req).Status != http.StatusBadGateway {
		t.Fatal("accepted redirect")
	}
	req.Path, req.Method = "/integrations/pve/api2/extjs/nodes/pve/qemu/100/config", "PUT"
	req.Body, req.PVECSRF, req.Query = []byte("cores=4"), "csrf-fixture", "test=1"
	if res := call(req); res.Status != 200 || string(res.Body) != `{"success":1}` {
		t.Fatalf("API response: %+v", res)
	}
	req.PVETicket = "ticket; another=bad"
	if call(req).Status != 400 {
		t.Fatal("accepted multiple cookies")
	}
	req.Path = "/integrations/pve//other.test/path"
	if call(req).Status != 400 {
		t.Fatal("accepted network path")
	}
	req.Method, req.Path, req.Prefix = "GET", "/integrations/pve/", "/host-console/19"
	if call(req).Status != 403 || calls != 3 {
		t.Fatal("accepted an unscoped PVE request")
	}
}
