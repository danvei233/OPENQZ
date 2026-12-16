package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type pendingNode struct{}

func (pendingNode) Execute(_ context.Context, _ master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	return master.NodeResult{Pending: true}, nil
}

func TestInstanceEditingAndDeletion(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/instances.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, pendingNode{})
	if err := s.Bootstrap(ctx, "admin", "admin-password"); err != nil {
		t.Fatal(err)
	}
	node, err := s.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "key", Options: map[string]any{"cpu_limit": "80", "os_size": 32, "bandwidth": 10}})
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginAdmin(ctx, "admin", "admin-password")
	if err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(s, httpapi.Config{})
	request := func(method, path, body string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, want, w.Body)
		}
		var data map[string]any
		if w.Body.Len() > 0 {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data
	}
	createBody := `{"name":"vm","nodeId":"` + node.ID + `","os":"ubuntu","osType":"ubuntu","osPassword":"system-password","panelPassword":"panel-password","cpu":1,"memoryMB":512`
	request("POST", "/api/v1/admin/instances", createBody+`}`, 400)
	request("POST", "/api/v1/admin/instances", createBody+`,"diskGB":-1}`, 400)
	created := request("POST", "/api/v1/admin/instances", createBody+`,"diskGB":0}`, 202)
	create := master.Task{ID: businessID(t, created["id"]), InstanceID: businessID(t, created["instanceId"])}
	if err := s.Callback(ctx, create.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	session, err := s.LoginPortal(ctx, "instance", "vm", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/admin/instances/" + create.InstanceID
	request("PUT", path+"/config", `{"cpu":1,"memoryMB":512}`, 400)
	request("PUT", path+"/config", `{"cpu":1,"memoryMB":512,"diskGB":-1}`, 400)
	zeroDisk := request("PUT", path+"/config", `{"cpu":1,"memoryMB":512,"diskGB":0}`, 202)
	if err := s.Callback(ctx, businessID(t, zeroDisk["id"]), "update", true); err != nil {
		t.Fatal(err)
	}
	withoutDataDisk, err := db.Instance(ctx, create.InstanceID)
	if err != nil || withoutDataDisk.DiskGB != 0 {
		t.Fatalf("data disk zero was lost: %+v %v", withoutDataDisk, err)
	}
	request("PUT", path, `{"remark":"test remark"}`, 200)
	configuration := `{"cpu":2,"memoryMB":1024,"diskGB":20,"configuration":{"cpu_limit":65,"bandwidth":30,"os_size":40}}`
	task := request("PUT", path+"/config", configuration, 202)
	instance, err := db.Instance(ctx, create.InstanceID)
	if err != nil || instance.CPU != 1 || instance.Remark != "test remark" {
		t.Fatalf("premature update: %+v %v", instance, err)
	}
	if instance.Configuration["cpu_limit"] != float64(80) || instance.Configuration["bandwidth"] != float64(10) {
		t.Fatalf("pending configuration changed: %+v", instance.Configuration)
	}
	if err := s.Callback(ctx, businessID(t, task["id"]), "update", false); err != nil {
		t.Fatal(err)
	}
	instance, _ = db.Instance(ctx, create.InstanceID)
	if instance.CPU != 1 || instance.Configuration["cpu_limit"] != float64(80) || instance.Configuration["bandwidth"] != float64(10) {
		t.Fatalf("failed update changed config: %+v", instance)
	}
	task = request("PUT", path+"/config", configuration, 202)
	if err := s.Callback(ctx, businessID(t, task["id"]), "update", true); err != nil {
		t.Fatal(err)
	}
	instance, _ = db.Instance(ctx, create.InstanceID)
	if instance.CPU != 2 || instance.MemoryMB != 1024 || instance.DiskGB != 20 || instance.Configuration["cpu_limit"] != float64(65) || instance.Configuration["bandwidth"] != float64(30) || instance.Network["bandwidth"] != float64(30) || instance.Configuration["os_size"] != float64(40) {
		t.Fatalf("update not applied: %+v", instance)
	}
	request("PUT", path+"/config", `{"cpu":2,"memoryMB":1024,"diskGB":20,"configuration":{"os_size":20}}`, 400)
	request("PUT", path+"/config", `{"cpu":2,"memoryMB":1024,"diskGB":20,"configuration":{"api_key":"override"}}`, 400)
	request("PUT", path+"/config", `{"cpu":2,"memoryMB":1024,"diskGB":20,"configuration":{"cpu_limit":101}}`, 400)
	request("PUT", path+"/config", `{"cpu":2,"memoryMB":1024,"diskGB":20,"configuration":{"vlanid1":300}}`, 400)
	task = request("DELETE", path, "", 202)
	request("DELETE", path, "", 409)
	if err := s.Callback(ctx, businessID(t, task["id"]), "delete", false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Instance(ctx, create.InstanceID); err != nil {
		t.Fatal(err)
	}
	task = request("DELETE", path, "", 202)
	if err := s.Callback(ctx, businessID(t, task["id"]), "delete", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Callback(ctx, businessID(t, task["id"]), "delete", true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Instance(ctx, create.InstanceID); err == nil {
		t.Fatal("deleted instance remained")
	}
	if _, err := s.Session(ctx, session); err == nil {
		t.Fatal("deleted instance session remained")
	}
	if _, err := db.Task(ctx, businessID(t, task["id"])); err != nil {
		t.Fatal(err)
	}
}

type recordingNode struct{ calls []master.Node }

func (n *recordingNode) Execute(_ context.Context, node master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	n.calls = append(n.calls, node)
	return master.NodeResult{Pending: true}, nil
}

func TestInstanceUpdateUsesOriginalLimitsAndRejectsLegacyWithoutSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/snapshot.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nodeClient := &recordingNode{}
	service := master.New(db, nodeClient)
	node, err := service.AddNode(ctx, master.Node{Name: "snapshot-node", Type: "kvm", URL: "http://localhost", APIKey: "key", Options: map[string]any{"cpu_limit": 80}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := service.Create(ctx, master.Instance{Name: "new-vm", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Callback(ctx, task.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	node.Options["cpu_limit"] = 30
	if err = db.UpdateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	_, err = service.ManageInstance(ctx, task.InstanceID, master.Operation{Action: "update", CPU: 2, MemoryMB: 1024, DiskGB: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeClient.calls[len(nodeClient.calls)-1].Options["cpu_limit"]; got != float64(80) {
		t.Fatalf("updated using changed node limit: %v", got)
	}
	legacy := master.Instance{ID: "legacy", Name: "legacy-vm", NodeID: node.ID, State: "running", CPU: 1, MemoryMB: 512, DiskGB: 10}
	if err := db.Begin(ctx, legacy, master.Task{ID: "legacy-task", InstanceID: legacy.ID, Action: "create", State: "pending"}, true, master.Principal{Kind: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Finish(ctx, master.Task{ID: "legacy-task", InstanceID: legacy.ID, Action: "create"}, "succeeded", "running", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManageInstance(ctx, legacy.ID, master.Operation{Action: "update", CPU: 2, MemoryMB: 1024, DiskGB: 20}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("legacy configuration was dispatched: %v", err)
	}
}
