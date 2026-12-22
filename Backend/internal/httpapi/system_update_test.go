package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
	"openqz/internal/updater"
)

func TestSystemUpdateStepUpAndAudit(t *testing.T) {
	db, e := store.Open("sqlite", t.TempDir()+"/update.db", make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx := context.Background()
	svc := master.New(db, fixture{})
	const password = "test-account-password"
	if e = svc.Bootstrap(ctx, "root", password); e != nil {
		t.Fatal(e)
	}
	token, e := svc.LoginAdmin(ctx, "root", password)
	if e != nil {
		t.Fatal(e)
	}
	m, e := updater.New("v1.0.0", db)
	if e != nil {
		t.Fatal(e)
	}
	router := httpapi.New(svc, httpapi.Config{Updater: m})
	call := func(action, body, auth string, status int) string {
		t.Helper()
		method := "POST"
		if action == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/v1/admin/system-update"+action, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d want %d", action, w.Code, status)
		}
		return w.Body.String()
	}
	call("", "", "", 401)
	call("/enroll", `{"password":"wrong"}`, token, 403)
	var reply struct{ Secret string }
	if e = json.Unmarshal([]byte(call("/enroll", `{"password":"test-account-password"}`, token, 200)), &reply); e != nil || reply.Secret == "" {
		t.Fatal("enrollment failed")
	}
	code, e := totp.GenerateCode(reply.Secret, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	body := fmt.Sprintf(`{"source":"cnb","channel":"beta","auto_check":false,"code":"%s"}`, code)
	call("/settings", body, token, 200)
	call("/settings", body, token, 400)
	call("/enroll", `{"password":"test-account-password"}`, token, 400)
	m, e = updater.New("v1.0.0", db)
	if e != nil {
		t.Fatal(e)
	}
	router = httpapi.New(svc, httpapi.Config{Updater: m})
	got := call("", "", token, 200)
	if !strings.Contains(got, `"totp_enabled":true`) || !strings.Contains(got, `"channel":"beta"`) || strings.Contains(got, reply.Secret) {
		t.Fatal("incorrect status after restart")
	}
	rows, e := svc.AuditLogs(ctx, "root", 20, 0)
	if e != nil || len(rows) < 5 {
		t.Fatal("missing audit records")
	}
	for _, r := range rows {
		if strings.Contains(r.Path, password) || strings.Contains(r.Path, reply.Secret) {
			t.Fatal("credentials leaked")
		}
	}
}
