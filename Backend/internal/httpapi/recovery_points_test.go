package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestRecoveryPointPortalRoutes(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/portal-recovery.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, &portalNode{})
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string) master.Task {
		task, err := service.Create(ctx, master.Instance{Name: name, NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10, SnapshotLimit: 1}, "system-password", "panel-password")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "create", true); err != nil {
			t.Fatal(err)
		}
		return task
	}
	first, second := create("first-vm"), create("second-vm")
	token, err := service.LoginPortal(ctx, "instance", "first-vm", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(method, id, suffix string, expected int) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/portal/instances/"+id+"/recovery-points/"+suffix, strings.NewReader(""))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s: got %d want %d: %s", method, suffix, w.Code, expected, w.Body.String())
		}
	}
	request(http.MethodGet, first.InstanceID, "snapshot", http.StatusOK)
	request(http.MethodPost, second.InstanceID, "snapshot", http.StatusNotFound)
	request(http.MethodGet, second.InstanceID, "snapshot", http.StatusNotFound)
	request(http.MethodPost, first.InstanceID, "snapshot", http.StatusAccepted)
	request(http.MethodPost, first.InstanceID, "snapshot", http.StatusConflict)
}

func TestAdminLimitsPreserveDailyReinstallQuota(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/limits.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, &portalNode{})
	if err := service.Bootstrap(ctx, "root", "root-example-password"); err != nil {
		t.Fatal(err)
	}
	token, err := service.LoginAdmin(ctx, "root", "root-example-password")
	if err != nil {
		t.Fatal(err)
	}
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := service.Create(ctx, master.Instance{Name: "limits-vm", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	for _, body := range []string{
		`{"snapshotLimit":2,"backupLimit":3,"reinstallLimit":0}`,
		`{"snapshotLimit":1,"backupLimit":2}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/instances/"+task.InstanceID+"/recovery-limits", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("save limits: %d %s", response.Code, response.Body.String())
		}
		instance, err := service.Get(ctx, master.Principal{Kind: "admin"}, task.InstanceID)
		if err != nil || instance.ReinstallLimit == nil || *instance.ReinstallLimit != 0 {
			t.Fatalf("daily quota after %s: %+v %v", body, instance.ReinstallLimit, err)
		}
	}
}
