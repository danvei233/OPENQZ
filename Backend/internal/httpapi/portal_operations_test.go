package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type portalNode struct {
	calls      int
	err        error
	stateCalls int
}

func (p *portalNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.Action == "state" {
		p.stateCalls++
		return master.NodeResult{State: "stopped"}, nil
	}
	return master.NodeResult{Pending: true}, nil
}
func (p *portalNode) PortalOperation(_ context.Context, _ master.Node, _ master.Instance, action string, _ map[string]any) (map[string]any, error) {
	p.calls++
	return map[string]any{"action": action, "password": "node-response-secret", "vnc": "vnc-response-secret"}, p.err
}

func TestPortalInstanceOperationsAuthorization(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/portal.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nodeClient := &portalNode{}
	service := master.New(db, nodeClient)
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string) master.Task {
		task, err := service.Create(ctx, master.Instance{Name: name, NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "panel-password")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "create", true); err != nil {
			t.Fatal(err)
		}
		return task
	}
	first, second := create("vm-one"), create("vm-two")
	token, err := service.LoginPortal(ctx, "instance", "vm-one", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(method, id, suffix, body, bearer string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/portal/instances/"+id+suffix, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s: got %d want %d: %s", method, suffix, w.Code, expected, w.Body.String())
		}
		return w
	}
	request(http.MethodGet, second.InstanceID, "?view=snapshot", "", token, http.StatusNotFound)
	snapshot := request(http.MethodGet, first.InstanceID, "?view=snapshot", "", token, http.StatusOK)
	if nodeClient.stateCalls != 0 || !strings.Contains(snapshot.Body.String(), `"console":`) || snapshot.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("initial instance view must include console metadata without polling the host or caching private data")
	}
	live := request(http.MethodGet, first.InstanceID, "", "", token, http.StatusOK)
	if nodeClient.stateCalls != 1 || !strings.Contains(live.Body.String(), `"state":"stopped"`) {
		t.Fatal("regular detail request must still read the live state")
	}
	credentials := func(bearer, panel, system string) {
		t.Helper()
		w := request(http.MethodGet, first.InstanceID, "/credentials", "", bearer, http.StatusOK)
		var got map[string]string
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got["panelPassword"] != panel || got["systemPassword"] != system || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("incorrect credentials or missing no-store")
		}
	}
	request(http.MethodGet, first.InstanceID, "/credentials", "", "", http.StatusUnauthorized)
	request(http.MethodGet, second.InstanceID, "/credentials", "", token, http.StatusNotFound)
	credentials(token, "panel-password", "system-password")
	request(http.MethodGet, first.InstanceID, "/monitor", "", "", http.StatusUnauthorized)
	request(http.MethodGet, second.InstanceID, "/monitor", "", token, http.StatusNotFound)
	request(http.MethodGet, second.InstanceID, "/vnc", "", token, http.StatusNotFound)
	request(http.MethodGet, second.InstanceID, "/thumbnail", "", token, http.StatusNotFound)
	request(http.MethodGet, second.InstanceID, "/history/cpu", "", token, http.StatusNotFound)
	request(http.MethodPost, second.InstanceID, "/iso", `{"iso":"installer.iso"}`, token, http.StatusNotFound)
	request(http.MethodPost, second.InstanceID, "/system-password", `{"password":"system-password"}`, token, http.StatusNotFound)
	if nodeClient.calls != 0 {
		t.Fatal("unauthorized request reached node")
	}
	request(http.MethodGet, first.InstanceID, "/monitor", "", token, http.StatusOK)
	request(http.MethodGet, first.InstanceID, "/vnc", "", token, http.StatusOK)
	request(http.MethodGet, first.InstanceID, "/thumbnail", "", token, http.StatusOK)
	request(http.MethodGet, first.InstanceID, "/history/cpu", "", token, http.StatusOK)
	request(http.MethodGet, first.InstanceID, "/history/disk", "", token, http.StatusBadRequest)
	request(http.MethodPost, first.InstanceID, "/iso", `{"iso":"installer.iso"}`, token, http.StatusOK)
	request(http.MethodPost, first.InstanceID, "/boot-order", `{"boot":"CD"}`, token, http.StatusOK)
	instance, err := service.Get(ctx, master.Principal{Kind: "instance", ID: first.InstanceID}, first.InstanceID)
	if err != nil || instance.MountedISO != "installer.iso" || instance.BootMode != "CD" {
		t.Fatalf("boot settings not persisted: %#v, %v", instance, err)
	}
	request(http.MethodPost, first.InstanceID, "/iso", `{"iso":""}`, token, http.StatusOK)
	request(http.MethodPost, first.InstanceID, "/iso", `{"iso":""}`, token, http.StatusOK)
	request(http.MethodPost, first.InstanceID, "/system-password", `{"password":"ChangedSystemPass9!"}`, token, http.StatusOK)
	request(http.MethodPost, first.InstanceID, "/sync-time", `{"enabled":true}`, token, http.StatusOK)
	if nodeClient.calls != 10 {
		t.Fatalf("node calls: %d", nodeClient.calls)
	}
	nodeClient.err = master.ErrInvalid
	request(http.MethodPost, first.InstanceID, "/iso", `{"iso":"rejected.iso"}`, token, http.StatusBadRequest)
	nodeClient.err = nil
	instance, err = service.Get(ctx, master.Principal{Kind: "instance", ID: first.InstanceID}, first.InstanceID)
	if err != nil || instance.BusyTask != "" || instance.MountedISO != "" {
		t.Fatalf("rejected ISO operation changed settings: %#v, %v", instance, err)
	}
	request(http.MethodPost, second.InstanceID, "/panel-password", `{"password":"new-panel-password"}`, token, http.StatusNotFound)
	request(http.MethodPost, first.InstanceID, "/panel-password", `{"password":"new-panel-password"}`, token, http.StatusOK)
	nextToken, err := service.LoginPortal(ctx, "instance", "vm-one", "new-panel-password")
	if err != nil {
		t.Fatalf("new panel password: %v", err)
	}
	nodeClient.err = errors.New("node failed with ChangedSystemPass9! and vnc-response-secret")
	request(http.MethodPost, first.InstanceID, "/system-password?password=query-secret", `{"password":"UnconfirmedSystemPass9!"}`, nextToken, http.StatusConflict)
	nodeClient.err = nil
	credentials(nextToken, "new-panel-password", "ChangedSystemPass9!")
	instance, err = service.Get(ctx, master.Principal{Kind: "instance", ID: first.InstanceID}, first.InstanceID)
	if err != nil || instance.BusyTask == "" || instance.State != "running" {
		t.Fatalf("uncertain operation released reservation: %#v, %v", instance, err)
	}
	tasks, err := service.Tasks(ctx, master.Principal{Kind: "admin"}, first.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[string]int)
	for _, task := range tasks {
		counts[task.Action+"-"+task.State]++
	}
	expected := map[string]int{
		"create-succeeded": 1, "iso-mount-succeeded": 3, "iso-mount-failed": 1, "boot-order-succeeded": 1,
		"password-succeeded": 1, "password-unknown": 1, "sync-time-succeeded": 1, "panel-password-succeeded": 1,
	}
	if len(tasks) != 10 {
		t.Fatalf("synchronous operations missing tasks: %#v", counts)
	}
	for key, count := range expected {
		if counts[key] != count {
			t.Fatalf("task %s: got %d want %d", key, counts[key], count)
		}
	}
	logs, err := service.AuditLogs(ctx, "instance:"+first.InstanceID, 100, 0)
	if err != nil || len(logs) != 12 {
		t.Fatalf("portal mutation audit rows: %d, %v", len(logs), err)
	}
	records, err := json.Marshal(struct {
		Tasks []master.Task
		Logs  []master.AuditLog
	}{tasks, logs})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ChangedSystemPass9!", "new-panel-password", "node-response-secret", "vnc-response-secret", "query-secret"} {
		if strings.Contains(string(records), secret) {
			t.Fatalf("sensitive value leaked into operation records: %s", secret)
		}
	}
	if _, err := service.LoginPortal(ctx, "instance", "vm-one", "panel-password"); err == nil {
		t.Fatal("old panel password still works")
	}
	if _, err := service.Session(ctx, token); err == nil {
		t.Fatal("previous instance session still works")
	}
}
