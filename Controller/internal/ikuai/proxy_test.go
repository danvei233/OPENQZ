package ikuai

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRouterProxyLogsInAndRewritesResources(t *testing.T) {
	logins := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			logins++
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "secret-session", Path: "/"})
			w.Write([]byte(`{"Result":10000}`))
			return
		}
		if cookie, err := r.Cookie("sess_key"); err != nil || cookie.Value != "secret-session" {
			t.Error("missing router authentication")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head></head><body><script src="/static/app.js"></script><img src="http://` + r.Host + `/favicon64.ico"></body></html>`))
	}))
	defer upstream.Close()
	client, err := New(Config{URL: upstream.URL, Username: "operator", Password: "router-secret"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		request := httptest.NewRequest("GET", "/integrations/ikuai/", nil)
		request.Header.Set("X-OpenQZ-Panel-Origin", "https://master.example")
		request.Header.Set("X-OpenQZ-Panel-Prefix", "/host-console/7/assets/token")
		recorder := httptest.NewRecorder()
		client.ServeHTTP(recorder, request)
		body := recorder.Body.String()
		if recorder.Code != 200 || !strings.Contains(body, `src="https://master.example/host-console/7/assets/token/integrations/ikuai/static/app.js"`) || !strings.Contains(body, "XMLHttpRequest.prototype.open") {
			t.Fatalf("proxy response %d %s", recorder.Code, body)
		}
		if !strings.Contains(body, "upstream+'/')") || !strings.Contains(body, upstream.URL) {
			t.Fatalf("proxy omitted upstream URL rewriting: %s", body)
		}
		if strings.Contains(body, "router-secret") || strings.Contains(body, "secret-session") || recorder.Header().Get("Set-Cookie") != "" {
			t.Fatal("router credentials exposed")
		}
	}
	if logins != 1 {
		t.Fatalf("unexpected logins %d", logins)
	}
}

func TestRouterResourceURLRewritesRouterAndRootPaths(t *testing.T) {
	upstream, err := url.Parse("http://192.0.2.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	proxy := "https://master.example/panel/assets/key/integrations/ikuai/"
	for input, expected := range map[string]string{
		"/static/app.js": proxy + "static/app.js",
		"http://192.0.2.1:8080/static/app.js?v=1": proxy + "static/app.js?v=1",
		"https://other.example/static/app.js":     "https://other.example/static/app.js",
	} {
		if actual := routerResourceURL(input, upstream, proxy); actual != expected {
			t.Errorf("%q mapped to %q, want %q", input, actual, expected)
		}
	}
}
