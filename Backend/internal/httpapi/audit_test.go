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

func TestAdminAuditLog(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/audit.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := master.New(db, fixture{})
	if err := svc.Bootstrap(context.Background(), "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(svc, httpapi.Config{})
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		return result
	}
	login := call("POST", "/api/v1/admin/login", "", `{"username":"root","password":"sample-root-password"}`)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("login: %s %v", login.Body, err)
	}
	create := call("POST", "/api/v1/admin/admins", session.Token, `{"username":"worker","displayName":"Worker","password":"secret-password"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create: %s", create.Body)
	}
	workerLogin := call("POST", "/api/v1/admin/login", "", `{"username":"worker","password":"secret-password"}`)
	var worker struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(workerLogin.Body.Bytes(), &worker); err != nil || worker.Token == "" {
		t.Fatalf("worker login: %s %v", workerLogin.Body, err)
	}
	denied := call("GET", "/api/v1/admin/audit-logs", worker.Token, "")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("worker access got %d", denied.Code)
	}
	logs := call("GET", "/api/v1/admin/audit-logs", session.Token, "")
	if logs.Code != http.StatusOK {
		t.Fatalf("logs: %d %s", logs.Code, logs.Body)
	}
	var rows []struct {
		Actor  string `json:"actor"`
		Method string `json:"method"`
		Path   string `json:"path"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal(logs.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0].Actor != "root" || rows[0].Method != "POST" || rows[0].Path != "/api/v1/admin/admins" || rows[0].Status != http.StatusCreated {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	if strings.Contains(logs.Body.String(), "secret-password") {
		t.Fatal("password leaked to log")
	}
	clear := call("DELETE", "/api/v1/admin/audit-logs", session.Token, "")
	if clear.Code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", clear.Code, clear.Body)
	}
	after := call("GET", "/api/v1/admin/audit-logs", session.Token, "")
	if err := json.Unmarshal(after.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Method != "DELETE" {
		t.Fatalf("clear should be recorded: %s %v", after.Body, err)
	}
}
