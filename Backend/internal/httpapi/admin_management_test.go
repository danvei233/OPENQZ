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

func TestAdminPermissionsAndCRUD(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/auth.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(context.Background(), "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(s, httpapi.Config{})
	request := func(method, path, token, body string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		var data map[string]any
		if len(w.Body.Bytes()) > 0 && w.Body.Bytes()[0] == '{' {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data
	}
	base := "/api/v1/admin"
	root := request("POST", base+"/login", "", `{"username":"root","password":"sample-root-password"}`, http.StatusOK)["token"].(string)
	role := request("POST", base+"/roles", root, `{"name":"Node viewer","description":"read-only","permissions":["nodes.read"]}`, http.StatusCreated)
	roleID := businessID(t, role["id"])
	request("POST", base+"/admins", root, `{"username":"operator","displayName":"Operator","password":"sample-operator","roleIds":["`+roleID+`"],"permissions":[]}`, http.StatusCreated)
	operator := request("POST", base+"/login", "", `{"username":"operator","password":"sample-operator"}`, http.StatusOK)["token"].(string)
	request("GET", base+"/nodes", operator, "", http.StatusOK)
	request("POST", base+"/nodes", operator, `{"name":"node","type":"kvm","url":"http://localhost","apiKey":"secret"}`, http.StatusForbidden)
	request("GET", base+"/admins", operator, "", http.StatusForbidden)
	request("PUT", base+"/roles/"+roleID, root, `{"name":"Node editor","description":"edit","permissions":["nodes.read","nodes.write"]}`, http.StatusOK)
	node := request("POST", base+"/nodes", operator, `{"name":"node","type":"kvm","url":"http://localhost","apiKey":"secret"}`, http.StatusCreated)
	nodeID := businessID(t, node["id"])
	request("PUT", base+"/nodes/"+nodeID, operator, `{"name":"updated","type":"kvm","url":"http://localhost","apiKey":""}`, http.StatusOK)
	saved, err := db.Node(context.Background(), nodeID)
	if err != nil || saved.APIKey != "secret" {
		t.Fatalf("node credential lost: %v", err)
	}
	request("DELETE", base+"/nodes/"+nodeID, operator, "", http.StatusNoContent)
	request("DELETE", base+"/roles/"+roleID, root, "", http.StatusConflict)
	request("PUT", base+"/admins/operator", root, `{"displayName":"Operator","disabled":true,"roleIds":[],"permissions":[]}`, http.StatusOK)
	request("GET", base+"/nodes", operator, "", http.StatusUnauthorized)
	request("DELETE", base+"/roles/"+roleID, root, "", http.StatusNoContent)
	request("DELETE", base+"/admins/operator", root, "", http.StatusNoContent)
	request("DELETE", base+"/admins/root", root, "", http.StatusConflict)
}

func TestAdminNodeCredentials(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/node-credentials.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	for username, permission := range map[string]string{"reader": "nodes.read", "writer": "nodes.write"} {
		_, err := s.SaveAdmin(ctx, "root", master.Admin{Username: username, DisplayName: username, Permissions: []string{permission}}, "example-password", true)
		if err != nil {
			t.Fatal(err)
		}
	}
	const originalKey = "example-original-node-key"
	const replacementKey = "example-replacement-node-key"
	node, err := s.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: originalKey})
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(s, httpapi.Config{})
	const base = "/api/v1/admin"
	request := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d; want %d", method, path, w.Code, want)
		}
		return w
	}
	login := func(username, password string) string {
		t.Helper()
		body, err := json.Marshal(map[string]string{"username": username, "password": password})
		if err != nil {
			t.Fatal(err)
		}
		w := request(http.MethodPost, "/login", "", string(body), http.StatusOK)
		var session struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || session.Token == "" {
			t.Fatal("expected a session token")
		}
		return session.Token
	}
	requireNoKey := func(w *httptest.ResponseRecorder) {
		t.Helper()
		for _, credential := range []string{`"apiKey"`, originalKey, replacementKey} {
			if strings.Contains(w.Body.String(), credential) {
				t.Fatal("response exposed node credentials")
			}
		}
	}
	reader := login("reader", "example-password")
	writer := login("writer", "example-password")
	root := login("root", "sample-root-password")
	path := "/nodes/" + node.ID
	requireNoKey(request(http.MethodGet, "/nodes", reader, "", http.StatusOK))
	requireNoKey(request(http.MethodGet, "/nodes", root, "", http.StatusOK))
	requireNoKey(request(http.MethodGet, path+"/credentials", "", "", http.StatusUnauthorized))
	requireNoKey(request(http.MethodGet, path+"/credentials", reader, "", http.StatusForbidden))
	requireNoKey(request(http.MethodGet, "/nodes/nonexistent/credentials", writer, "", http.StatusNotFound))
	requireKey := func(expected string) {
		t.Helper()
		w := request(http.MethodGet, path+"/credentials", writer, "", http.StatusOK)
		var data map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data) != 1 || data["apiKey"] != expected {
			t.Fatal("incorrect node credentials response")
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("node credentials response is missing no-store")
		}
	}
	requireKey(originalKey)
	const update = `{"name":"renamed","type":"kvm","url":"http://localhost","apiKey":`
	requireNoKey(request(http.MethodPut, path, writer, update+`""}`, http.StatusOK))
	requireKey(originalKey)
	requireNoKey(request(http.MethodPut, path, writer, update+`"`+replacementKey+`"}`, http.StatusOK))
	requireKey(replacementKey)
}

func TestCustomerDisableControlsInstanceLogin(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/customer.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	s := master.New(db, fixture{})
	node, err := s.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	customer, err := s.AddCustomer(ctx, "customer", "Customer", "customer-password")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Create(ctx, master.Instance{Name: "vm", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "instance-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Assign(ctx, task.InstanceID, customer.ID); err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginPortal(ctx, "instance", "vm", "instance-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateCustomer(ctx, master.Customer{ID: customer.ID, DisplayName: "Customer", Disabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, token); err != nil {
		t.Fatal("instance login should remain enabled", err)
	}
	if _, err := s.UpdateCustomer(ctx, master.Customer{ID: customer.ID, DisplayName: "Customer", Disabled: true, DisableInstanceLogin: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, token); err == nil {
		t.Fatal("instance session should be rejected")
	}
	if _, err := s.LoginPortal(ctx, "instance", "vm", "instance-password"); err == nil {
		t.Fatal("instance login should be rejected")
	}
	if err := s.DeleteCustomer(ctx, customer.ID); err != master.ErrConflict {
		t.Fatalf("customer with instances should be retained: %v", err)
	}
	if err := s.DeleteNode(ctx, node.ID); err != master.ErrConflict {
		t.Fatalf("node with instances should be retained: %v", err)
	}
}

func TestResourceCatalogCRUD(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/resources.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(context.Background(), "root", "sample-root-password"); err != nil {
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
			t.Fatalf("%s %s got %d want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		var result map[string]any
		if rec.Body.Len() > 0 && rec.Body.Bytes()[0] == '{' {
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	base := "/api/v1/admin"
	token := request("POST", base+"/login", "", `{"username":"root","password":"sample-root-password"}`, 200)["token"].(string)
	area := request("POST", base+"/resources/areas", token, `{"name":"华东","remark":"备注","disabled":false}`, 201)
	id := businessID(t, area["id"])
	request("POST", base+"/resources/lines", token, `{"name":"缺少地区"}`, 400)
	line := request("POST", base+"/resources/lines", token, `{"name":"线路","areaId":"`+id+`","snapshotNum":2,"imageIds":[]}`, 201)
	request("GET", base+"/resources/areas", token, "", 200)
	request("DELETE", base+"/resources/areas/"+id, token, "", 409)
	request("PUT", base+"/resources/areas/"+id, token, `{"name":"华南","remark":"更改","disabled":true}`, 200)
	request("DELETE", base+"/resources/lines/"+businessID(t, line["id"]), token, "", 204)
	request("DELETE", base+"/resources/areas/"+id, token, "", 204)
	request("POST", base+"/resources/areas", token, `{"name":""}`, 400)
	request("GET", base+"/resources/nonexistent", token, "", 400)
	pool := request("POST", base+"/resources/ip-pools", token, `{"name":"Test pool"}`, 201)
	poolID := businessID(t, pool["id"])
	request("POST", base+"/resources/public-ips", token, `{"ip":"192.0.2.1","poolId":"`+poolID+`"}`, 400)
	request("POST", base+"/resources/public-ips/batch", token, `{"start":"192.0.2.1","end":"192.0.2.3","netmask":"255.255.255.0","poolId":"`+poolID+`"}`, 400)
	request("POST", base+"/resources/public-ips/batch", token, `{"start":"192.0.2.1","end":"192.0.2.3","netmask":"255.255.255.0","gateway":"192.0.2.254","poolId":"`+poolID+`"}`, 201)
	request("POST", base+"/resources/public-ips/batch", token, `{"start":"192.0.2.3","end":"192.0.2.4","netmask":"255.255.255.0","gateway":"192.0.2.254","poolId":"`+poolID+`"}`, 409)
	rows, err := db.Resources(context.Background(), "public-ips")
	if err != nil || len(rows) != 3 {
		t.Fatalf("batch should be atomic, got %d rows: %v", len(rows), err)
	}
	request("DELETE", base+"/resources/ip-pools/"+poolID, token, "", 409)
}
