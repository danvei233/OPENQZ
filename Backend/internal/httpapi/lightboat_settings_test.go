package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/lightboat"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestLightboatKeyLifecycle(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open("sqlite", t.TempDir()+"/keys.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginAdmin(ctx, "root", "sample-root-password")
	if err != nil {
		t.Fatal(err)
	}
	newHandler := func(env string) http.Handler {
		adapter, err := lightboat.New(ctx, s, db, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return httpapi.New(s, httpapi.Config{Lightboat: adapter, LightboatKey: env})
	}
	h := newHandler("")
	const settings = "/api/v1/admin/settings/lightboat"
	const line = "/index.php/api/cloud/line"
	const next = "new-billing-key-for-this-test-only"
	call := func(method, path, auth, key, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if key != "" {
			req.Header.Set("apikey", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		res := w.Body.String()
		if w.Code != want || strings.Contains(res, billingKey) || strings.Contains(res, next) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, res)
		}
		return res
	}
	call("GET", line, "", billingKey, "", 404)
	call("GET", settings, "", "", "", 401)
	_, err = s.SaveAdmin(ctx, "root", master.Admin{Username: "editor", DisplayName: "Editor", Permissions: []string{"settings.read", "settings.write"}}, "test-editor-password", true)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := s.LoginAdmin(ctx, "editor", "test-editor-password")
	if err != nil {
		t.Fatal(err)
	}
	call("GET", settings, editor, "", "", 403)
	call("PUT", settings, editor, "", `{"enabled":true,"key":"`+billingKey+`"}`, 403)
	call("PUT", settings, token, "", `{}`, 400)
	call("PUT", settings, token, "", `{"enabled":true,"key":"short"}`, 400)
	call("PUT", settings, token, "", `{"enabled":true,"key":"`+billingKey+`"}`, 200)
	call("GET", line, "", billingKey, "", 200)
	call("GET", "/api/v1/site", "", "", "", 200)
	h = newHandler("")
	if !strings.Contains(call("GET", settings, token, "", "", 200), `"enabled":true`) {
		t.Fatal("not persisted")
	}
	call("PUT", settings, token, "", `{"enabled":true,"key":"`+next+`"}`, 200)
	call("GET", line, "", billingKey, "", 401)
	call("GET", "/api/cloud/line", "", next, "", 200)
	call("PUT", settings, token, "", `{"enabled":false}`, 200)
	h = newHandler(billingKey)
	call("GET", line, "", billingKey, "", 404)
	call("GET", line, "", next, "", 404)
}
