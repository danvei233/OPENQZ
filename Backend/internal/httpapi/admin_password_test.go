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

func TestAdminChangesOwnPassword(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/admin.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, fixture{})
	ctx := context.Background()
	if err := service.Bootstrap(ctx, "root", "root-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "root", master.Admin{
		Username: "operator", DisplayName: "Operator",
	}, "operator-password", true); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(method, path, token, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		result := map[string]any{}
		if rec.Body.Len() > 0 && rec.Body.Bytes()[0] == '{' {
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	base := "/api/v1/admin"
	token := request("POST", base+"/login", "", `{"username":"operator","password":"operator-password"}`, http.StatusOK)["token"].(string)
	request("PUT", base+"/me/password", token, `{"oldPassword":"wrong-password","newPassword":"new-operator-password"}`, http.StatusBadRequest)
	request("GET", base+"/me", token, "", http.StatusOK)
	request("PUT", base+"/me/password", token, `{"oldPassword":"operator-password","newPassword":"short"}`, http.StatusBadRequest)
	request("PUT", base+"/me/password", token, `{"oldPassword":"operator-password","newPassword":"new-operator-password"}`, http.StatusNoContent)
	request("GET", base+"/me", token, "", http.StatusUnauthorized)
	request("POST", base+"/login", "", `{"username":"operator","password":"operator-password"}`, http.StatusUnauthorized)
	request("POST", base+"/login", "", `{"username":"operator","password":"new-operator-password"}`, http.StatusOK)
}
