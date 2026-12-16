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

func TestInstanceNetworkAPI(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/network.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := service.Create(ctx, master.Instance{Name: "vm", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10,
		Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.5", "netmask": "255.255.255.0"}}}, "password-123", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, task.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	token, err := service.LoginAdmin(ctx, "root", "sample-root-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	do := func(method, path string, status int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("%s %s returned %d: %s", method, path, out.Code, out.Body)
		}
		return out
	}
	path := "/api/v1/admin/instances/" + task.InstanceID + "/network"
	read := do(http.MethodGet, path, http.StatusOK)
	if !strings.Contains(read.Body.String(), "192.0.2.5") {
		t.Fatalf("missing IP: %s", read.Body)
	}
	result := do(http.MethodPost, path+"/reset", http.StatusAccepted)
	var reset wireTask
	if err := json.Unmarshal(result.Body.Bytes(), &reset); err != nil {
		t.Fatal(err)
	}
	if reset.Action != "reset_network" || reset.State != "succeeded" {
		t.Fatalf("unexpected task: %+v", reset)
	}
	saved, err := db.Instance(ctx, task.InstanceID)
	if err != nil || saved.BusyTask != "" {
		t.Fatalf("instance remained busy: %+v %v", saved, err)
	}
}
