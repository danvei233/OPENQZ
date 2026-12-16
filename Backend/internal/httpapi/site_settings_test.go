package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestSiteSettings(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/site.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(context.Background(), "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	login := call("POST", "/api/v1/admin/login", "", `{"username":"root","password":"sample-root-password"}`)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("login: %s %v", login.Body, err)
	}
	updated := call("PUT", "/api/v1/admin/settings/site", session.Token, `{"title":"Example Cloud","description":"Cloud services","logo":"/logo.png","background":"https://example.com/bg.png","email":"hello@example.com"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("save: %d %s", updated.Code, updated.Body)
	}
	public := call("GET", "/api/v1/site", "", "")
	if public.Code != http.StatusOK || !strings.Contains(public.Body.String(), "Example Cloud") || !strings.Contains(public.Body.String(), "/logo.png") {
		t.Fatalf("public site settings: %d %s", public.Code, public.Body)
	}
	invalid := call("PUT", "/api/v1/admin/settings/site", session.Token, `{"title":"Example","logo":"javascript:alert(1)"}`)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid image URL: %d %s", invalid.Code, invalid.Body)
	}
}
