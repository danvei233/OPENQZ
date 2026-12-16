package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type portalPowerNode struct{ poweroffs int }

func (p *portalPowerNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "create", "reinstall":
		return master.NodeResult{Pending: true}, nil
	case "poweroff":
		p.poweroffs++
		return master.NodeResult{State: "stopped"}, nil
	case "lock":
		return master.NodeResult{State: "locked"}, nil
	default:
		return master.NodeResult{State: "running"}, nil
	}
}

func TestPortalPoweroffOwnershipGuardsAndAudit(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/portal-poweroff.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &portalPowerNode{}
	svc := master.New(db, client)
	node, err := svc.AddNode(ctx, master.Node{Name: "node", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := svc.AddCustomer(ctx, "owner", "Owner", "customer-password")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.AddCustomer(ctx, "other", "Other", "customer-password")
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(ctx, master.Instance{Name: "power-vm", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, created.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.Assign(ctx, created.InstanceID, owner.ID); err != nil {
		t.Fatal(err)
	}
	ownerToken, err := svc.LoginPortal(ctx, "customer", owner.Username, "customer-password")
	if err != nil {
		t.Fatal(err)
	}
	otherToken, err := svc.LoginPortal(ctx, "customer", other.Username, "customer-password")
	if err != nil {
		t.Fatal(err)
	}
	instanceToken, err := svc.LoginPortal(ctx, "instance", "power-vm", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(svc, httpapi.Config{})
	request := func(token, instanceID, action string, expected int) wireTask {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/portal/instances/"+instanceID+"/actions", strings.NewReader(`{"action":"`+action+`"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != expected {
			t.Fatalf("%s got %d want %d: %s", action, resp.Code, expected, resp.Body)
		}
		var task wireTask
		if expected == http.StatusAccepted {
			if err := json.Unmarshal(resp.Body.Bytes(), &task); err != nil {
				t.Fatal(err)
			}
			if task.Action != "poweroff" || task.State != "succeeded" {
				t.Fatalf("poweroff task: %+v", task)
			}
		}
		return task
	}
	request(instanceToken, "another-instance", "poweroff", http.StatusNotFound)
	request(otherToken, created.InstanceID, "poweroff", http.StatusNotFound)
	for _, action := range []string{"lock", "unlock", "recreate"} {
		request(ownerToken, created.InstanceID, action, http.StatusForbidden)
	}
	for _, token := range []string{ownerToken, instanceToken} {
		task := request(token, created.InstanceID, "poweroff", http.StatusAccepted)
		stored, err := db.Task(ctx, task.ID.String())
		if err != nil || stored.Action != "poweroff" || stored.State != "succeeded" {
			t.Fatalf("persisted task: %+v, %v", stored, err)
		}
		instance, err := db.Instance(ctx, created.InstanceID)
		if err != nil || instance.State != "stopped" || instance.BusyTask != "" {
			t.Fatalf("poweroff instance state: %+v, %v", instance, err)
		}
	}
	admin := master.Principal{Kind: "admin"}
	if _, err := svc.Act(ctx, admin, created.InstanceID, master.Operation{Action: "lock"}); err != nil {
		t.Fatal(err)
	}
	request(ownerToken, created.InstanceID, "poweroff", http.StatusConflict)
	if _, err := svc.Act(ctx, admin, created.InstanceID, master.Operation{Action: "unlock"}); err != nil {
		t.Fatal(err)
	}
	reinstall, err := svc.Act(ctx, admin, created.InstanceID, master.Operation{Action: "reinstall", OS: "ubuntu", OSType: "ubuntu", Password: "system-password"})
	if err != nil {
		t.Fatal(err)
	}
	request(instanceToken, created.InstanceID, "poweroff", http.StatusConflict)
	if err := svc.Callback(ctx, reinstall.ID, "reinstall", true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.SetInstanceExpiry(ctx, created.InstanceID, &now, false); err != nil {
		t.Fatal(err)
	}
	if err := db.SetExpirySnapshot(ctx, created.InstanceID, master.ExpirySnapshot{Status: "applying", Action: "disconnect", PreviousState: "running", Deadline: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetExpirySnapshot(ctx, created.InstanceID, master.ExpirySnapshot{Status: "applied", Action: "disconnect", PreviousState: "running", Deadline: now, AppliedAt: now}); err != nil {
		t.Fatal(err)
	}
	request(instanceToken, created.InstanceID, "poweroff", http.StatusConflict)
	if client.poweroffs != 2 {
		t.Fatalf("unexpected node poweroff calls: %d", client.poweroffs)
	}
	logs, err := svc.AuditLogs(ctx, "", 100, 0)
	if err != nil || len(logs) != 10 {
		t.Fatalf("portal action audit rows: %d, %v", len(logs), err)
	}
	statusCounts := make(map[int]int)
	for _, row := range logs {
		if row.Actor != "customer:"+owner.ID && row.Actor != "customer:"+other.ID && row.Actor != "instance:"+created.InstanceID {
			t.Fatalf("unexpected actor: %s", row.Actor)
		}
		statusCounts[row.Status]++
	}
	for status, count := range map[int]int{http.StatusNotFound: 2, http.StatusForbidden: 3, http.StatusAccepted: 2, http.StatusConflict: 3} {
		if statusCounts[status] != count {
			t.Fatalf("audit status %d: got %d want %d", status, statusCounts[status], count)
		}
	}
}
