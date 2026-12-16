package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticSite(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"index.html":          "portal homepage",
		"admin/index.html":    "admin homepage",
		"admin-instance.html": "MMUI embed",
		"assets/portal.js":    "portal javascript",
		"admin/assets/app.js": "admin javascript",
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "private.html")
	if err := os.WriteFile(outside, []byte("private marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	hasLink := os.Symlink(outside, filepath.Join(dir, "link.html")) == nil

	handler, closeRoot, err := openStaticSite(dir, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte(r.URL.Path))
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeRoot()

	type testCase struct {
		path, method, accept     string
		status                   int
		body, location, frameCSP string
	}
	testCases := []testCase{
		{"/", "GET", "", 200, "portal homepage", "", ""},
		{"/admin/", "GET", "", 200, "admin homepage", "", ""},
		{"/admin?mode=1", "GET", "", 308, "", "/admin/?mode=1", ""},
		{"/admin/instances/123", "GET", "text/html", 200, "admin homepage", "", ""},
		{"/instances/123", "GET", "text/html", 200, "portal homepage", "", ""},
		{"/admin/instances/123", "GET", "application/json", 404, "", "", ""},
		{"/assets/portal.js", "GET", "", 200, "portal javascript", "", ""},
		{"/admin/assets/app.js", "GET", "", 200, "admin javascript", "", ""},
		{"/admin/assets/missing", "GET", "text/html", 404, "", "", ""},
		{"/admin/assets/missing.js", "GET", "text/html", 404, "", "", ""},
		{"/admin-instance.html", "GET", "", 200, "MMUI embed", "", "frame-ancestors 'self'"},
		{"/admin-instance.html?arg=1", "HEAD", "", 200, "", "", "frame-ancestors 'self'"},
		{"/%61dmin-instance.html", "GET", "", 404, "", "", ""},
		{"/admin-instance.html/", "GET", "text/html", 404, "", "", ""},
		{"/api", "GET", "text/html", 418, "/api", "", ""},
		{"/api/Callback/index", "POST", "", 418, "/api/Callback/index", "", ""},
		{"/api/v1/no-such-api", "GET", "text/html", 418, "/api/v1/no-such-api", "", ""},
		{"/host-console/1/", "GET", "text/html", 418, "/host-console/1/", "", ""},
		{"/host-console/1/api/plugins", "POST", "", 418, "/host-console/1/api/plugins", "", ""},
		{"/api/v1/../no-such-api", "GET", "text/html", 404, "", "", ""},
		{"/%2e%2e/private.html", "GET", "text/html", 404, "", "", ""},
		{"/admin//instances", "GET", "text/html", 404, "", "", ""},
		{"/.env", "GET", "", 404, "", "", ""},
		{"/admin-instance.html", "POST", "", 405, "", "", ""},
	}
	if hasLink {
		testCases = append(testCases, testCase{"/link.html", "GET", "text/html", 404, "", "", ""})
	}
	for _, tc := range testCases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set("Accept", tc.accept)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.status || w.Header().Get("Location") != tc.location || w.Header().Get("Content-Security-Policy") != tc.frameCSP {
				t.Fatalf("response: %d, headers %v, body %q", w.Code, w.Header(), w.Body)
			}
			if (tc.body != "" && !strings.Contains(w.Body.String(), tc.body)) || strings.Contains(w.Body.String(), "private marker") {
				t.Fatalf("unexpected body %q", w.Body)
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatalf("HEAD response contains a body")
			}
		})
	}
}

func TestDeploymentAccessModes(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, tc := range []struct {
		mode         deploymentMode
		method, path string
		status       int
	}{
		{deploymentMode{}, "DELETE", "/api/v1/admin/instances/id", 204},
		{deploymentMode{blockDelete: true}, "DELETE", "/api/v1/admin/instances/id", 403},
		{deploymentMode{blockDelete: true}, "DELETE", "/api/v1/admin/instances/id/", 403},
		{deploymentMode{blockDelete: true}, "DELETE", "/api/v1/admin/instances/id/network/rules/rule", 204},
		{deploymentMode{blockDelete: true}, "POST", "/api/callback/index", 204},
		{deploymentMode{readOnly: true}, "GET", "/api/v1/admin/instances", 204},
		{deploymentMode{readOnly: true}, "HEAD", "/api/v1/admin/instances", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/admin/login", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/admin/logout", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/portal/login", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/portal/logout", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/admin/instances/id/embed-session", 204},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/admin/instances/id/embed-session/", 403},
		{deploymentMode{readOnly: true}, "PUT", "/api/v1/admin/settings/expiry", 403},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/portal/register", 403},
		{deploymentMode{readOnly: true}, "POST", "/api/callback/index", 403},
		{deploymentMode{readOnly: true}, "POST", "/api/Callback/index", 403},
		{deploymentMode{readOnly: true}, "GET", "/api/v1/admin/instances/id/vnc", 403},
		{deploymentMode{readOnly: true}, "GET", "/api/v1/portal/instances/id/vnc/", 403},
		{deploymentMode{readOnly: true}, "POST", "/api/v1/admin/instances/id/actions", 403},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.mode.guard(api).ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body)
			}
		})
	}
}

func TestExpirySchedulerDisabledByDeploymentFlags(t *testing.T) {
	for _, tc := range []struct {
		flags   deploymentMode
		enabled bool
	}{
		{deploymentMode{}, true},
		{deploymentMode{blockDelete: true}, true},
		{deploymentMode{disableExpiry: true}, false},
		{deploymentMode{readOnly: true}, false},
	} {
		if tc.flags.expiryEnabled() != tc.enabled {
			t.Errorf("expiryEnabled for %+v: want %t", tc.flags, tc.enabled)
		}
	}
}

func TestReadDeploymentMode(t *testing.T) {
	t.Setenv("OPENQZ_STAGING_READ_ONLY", "true")
	t.Setenv("OPENQZ_DISABLE_EXPIRY_SCHEDULER", "false")
	t.Setenv("OPENQZ_BLOCK_INSTANCE_DELETE", "1")
	mode, err := readDeploymentMode()
	if err != nil || mode != (deploymentMode{readOnly: true, blockDelete: true}) {
		t.Fatalf("mode %+v, error %v", mode, err)
	}
	t.Setenv("OPENQZ_STAGING_READ_ONLY", "treu")
	if _, err := readDeploymentMode(); err == nil || !strings.Contains(err.Error(), "OPENQZ_STAGING_READ_ONLY") {
		t.Fatalf("expected error for invalid staging flag, got %v", err)
	}
}
