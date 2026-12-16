package httpapi_test

import (
	"bytes"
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

func TestPortalRegistrationCreatesCustomerSessionAndOwnedList(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/registration.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := master.New(db, &portalPowerNode{})
	handler := httpapi.New(svc, httpapi.Config{})
	request := func(method, path, token string, input any, expected int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != expected {
			t.Fatalf("%s %s got %d want %d: %s", method, path, resp.Code, expected, resp.Body)
		}
		return resp
	}
	input := map[string]any{
		"username": "  New.Customer  ", "displayName": " 新客户 ",
		"password": " customer-password ", "passwordConfirmation": " customer-password ",
		"kind": "admin", "super": true, "roleIds": []string{"all"}, "disabled": true,
	}
	resp := request(http.MethodPost, "/api/v1/portal/register", "", input, http.StatusCreated)
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil || len(result.Token) != 64 {
		t.Fatalf("registration session: %s, %v", resp.Body, err)
	}
	customer, err := db.CustomerByName(ctx, "new.customer")
	if err != nil || customer.DisplayName != "新客户" || customer.Disabled || customer.DisableInstanceLogin {
		t.Fatalf("customer: %+v, %v", customer, err)
	}
	principal, err := svc.Session(ctx, result.Token)
	if err != nil || principal.Kind != "customer" || principal.ID != customer.ID {
		t.Fatalf("principal: %+v, %v", principal, err)
	}
	if strings.Contains(resp.Body.String(), "password") || strings.Contains(resp.Body.String(), customer.PasswordHash) {
		t.Fatalf("registration response exposes credentials: %s", resp.Body)
	}
	request(http.MethodGet, "/api/v1/admin/customers", result.Token, nil, http.StatusForbidden)
	empty := request(http.MethodGet, "/api/v1/portal/instances", result.Token, nil, http.StatusOK)
	var instances []struct {
		Name string
		ID   json.Number
	}
	if err := json.Unmarshal(empty.Body.Bytes(), &instances); err != nil || len(instances) != 0 {
		t.Fatalf("new customer instances: %s, %v", empty.Body, err)
	}
	input["username"] = "NEW.CUSTOMER"
	input["password"] = "changed-password"
	input["passwordConfirmation"] = "changed-password"
	duplicate := request(http.MethodPost, "/api/v1/portal/register", "", input, http.StatusConflict)
	if !strings.Contains(duplicate.Body.String(), "账号已存在") {
		t.Fatalf("duplicate feedback: %s", duplicate.Body)
	}
	request(http.MethodPost, "/api/v1/portal/login", "", map[string]any{
		"mode": "customer", "username": "new.customer", "password": " customer-password ",
	}, http.StatusOK)
	node, err := svc.AddNode(ctx, master.Node{Name: "test-node", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"owned-vm", "other-vm"} {
		task, err := svc.Create(ctx, master.Instance{Name: name, NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "panel-password")
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Callback(ctx, task.ID, "create", true); err != nil {
			t.Fatal(err)
		}
		if name == "owned-vm" {
			if err := svc.Assign(ctx, task.InstanceID, customer.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	owned := request(http.MethodGet, "/api/v1/portal/instances", result.Token, nil, http.StatusOK)
	if err := json.Unmarshal(owned.Body.Bytes(), &instances); err != nil || len(instances) != 1 || instances[0].Name != "owned-vm" {
		t.Fatalf("owned customer instances: %s, %v", owned.Body, err)
	}
}

func TestPortalRegistrationRejectsInvalidFieldsWithoutCreatingCustomers(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/registration-invalid.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := master.New(db, &portalPowerNode{})
	handler := httpapi.New(svc, httpapi.Config{})
	for _, tc := range []struct{ name, field, value string }{
		{"confirmation mismatch", "passwordConfirmation", "different-password"},
		{"missing confirmation", "passwordConfirmation", ""},
		{"short password", "password", "1234567"},
		{"long password", "password", strings.Repeat("密", 25)},
		{"invalid account", "username", "invalid account"},
		{"long account", "username", strings.Repeat("a", 64)},
		{"blank display name", "displayName", "  "},
		{"long display name", "displayName", strings.Repeat("客", 54)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := map[string]string{
				"username": "valid-account", "displayName": "客户",
				"password": "valid-password", "passwordConfirmation": "valid-password",
			}
			input[tc.field] = tc.value
			if tc.field == "password" {
				input["passwordConfirmation"] = tc.value
			}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/portal/register", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("invalid registration got %d: %s", resp.Code, resp.Body)
			}
		})
	}
	customers, err := svc.Customers(ctx)
	if err != nil || len(customers) != 0 {
		t.Fatalf("invalid registration created customers: %+v, %v", customers, err)
	}
}
