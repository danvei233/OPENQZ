package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp/totp"
	rt "openqz/controller/internal/runtime"
	"openqz/update/updater"
)

func TestUpdateDisabledWithoutManagedController(t *testing.T) {
	router := (&Server{}).TrustedEngine(fstest.MapFS{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/system-update", nil))
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("disabled updates must return an uncached service error, got %d %s", w.Code, w.Body)
	}
}

type updateStore []byte

func (s *updateStore) LoadUpdateSettings() ([]byte, error) { return *s, nil }
func (s *updateStore) SaveUpdateSettings(b []byte) error   { *s = bytes.Clone(b); return nil }

func TestControllerUpdateEnrollmentRequiresAdminPanelAndPersists(t *testing.T) {
	var store updateStore
	audit, err := rt.OpenLog(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := func() *Server {
		m, err := updater.NewController("dev", &store)
		if err != nil {
			t.Fatal(err)
		}
		return &Server{Updater: m, HostID: 7, Manager: &rt.Manager{Log: audit}}
	}
	router := handler().TrustedEngine(fstest.MapFS{})
	call := func(prefix, method, action, body string, status int) []byte {
		t.Helper()
		req := Request{Method: method, Path: "/api/v1/system-update" + action, Prefix: prefix,
			Origin: "https://master.example", ContentType: "application/json", Body: []byte(body)}
		raw, _ := json.Marshal(req)
		out, err := Serve(context.Background(), router, raw)
		var res Response
		if err != nil || json.Unmarshal(out, &res) != nil || res.Status != status || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: expected status %d, got %d (%v)", method, action, status, res.Status, err)
		}
		return res.Body
	}
	const remote = "/host-console/7"
	for _, prefix := range []string{"", "/host-console/8", "/panel/assets/key", remote + "/assets/key"} {
		call(prefix, "GET", "", "", 403)
		call(prefix, "POST", "/enroll", "{}", 403)
	}
	var enrollment struct{ Secret, URI string }
	if err := json.Unmarshal(call(remote, "POST", "/enroll", "{}", 200), &enrollment); err != nil ||
		enrollment.Secret == "" || !strings.HasPrefix(enrollment.URI, "otpauth://totp/") {
		t.Fatal("missing authenticator enrollment")
	}
	call(remote, "PUT", "/settings", `{"source":"auto","channel":"release"}`, 400)
	code, err := totp.GenerateCode(enrollment.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"source":"github","channel":"beta","auto_check":false,"code":"%s"}`, code)
	call(remote, "PUT", "/settings", body, 200)
	events := audit.Tail()
	if len(events) != 1 || !strings.Contains(events[0].Message, "github") || strings.Contains(events[0].Message, code) || strings.Contains(events[0].Message, enrollment.Secret) {
		t.Fatal("missing settings audit or exposed credentials")
	}
	router = handler().TrustedEngine(fstest.MapFS{})
	data := call("/panel", "GET", "", "", 200)
	var status updater.Status
	if json.Unmarshal(data, &status) != nil || !status.TOTPEnabled || status.Settings.Source != "github" ||
		status.Settings.Channel != "beta" || status.Settings.AutoCheck || status.Blocked == "" ||
		status.Current != "dev" || bytes.Contains(data, []byte(enrollment.Secret)) {
		t.Fatal("invalid or sensitive controller update status")
	}
	call("/panel", "POST", "/enroll", "{}", 400)
	call("/panel", "PUT", "/settings", body, 400)
	for _, action := range []string{"/install", "/rollback"} {
		call(remote, "POST", action, `{"version":"v2.0.0","code":"123456"}`, 400)
	}
}
