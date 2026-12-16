package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"openqz/internal/master"
	"openqz/internal/qz"
	"openqz/internal/store"
)

type nodeHTTPResponse struct {
	mu        sync.Mutex
	status    int
	body      string
	truncated bool
	path      string
	calls     []string
}

func (n *nodeHTTPResponse) set(path string, status int, body string, truncated bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.path, n.status, n.body, n.truncated = path, status, body, truncated
}

func (n *nodeHTTPResponse) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, r.URL.Path)
	if n.path == "" || r.URL.Path != n.path {
		fmt.Fprint(w, `{"code":200}`)
		return
	}
	if n.truncated {
		w.Header().Set("Content-Length", "1024")
	}
	w.WriteHeader(n.status)
	fmt.Fprint(w, n.body)
}

func nodeHTTPFixture(t *testing.T) (*master.Service, *store.Store, *nodeHTTPResponse, master.Node) {
	t.Helper()
	db, err := store.Open("sqlite", t.TempDir()+"/node-http.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	response := &nodeHTTPResponse{}
	server := httptest.NewServer(response)
	t.Cleanup(server.Close)
	service := master.New(db, qz.New("https://master.example.test"))
	pool, err := service.SaveResource(context.Background(), "ip-pools", "", map[string]any{"name": "test-pool"}, true)
	if err != nil {
		t.Fatal(err)
	}
	node, err := service.AddNode(context.Background(), master.Node{
		Name: "node", Type: "kvm", URL: server.URL, APIKey: "fixture-key",
		Options: map[string]any{"iso_path": "/iso", "ip_pool_id": pool["id"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, db, response, node
}

func assertHTTPFailureTask(t *testing.T, db *store.Store, instanceID, action string) {
	t.Helper()
	ctx := context.Background()
	instance, err := db.Instance(ctx, instanceID)
	if err != nil || instance.BusyTask != "" || instance.State != "running" {
		t.Fatalf("HTTP rejection retained instance lock: %+v %v", instance, err)
	}
	tasks, err := db.Tasks(ctx, instanceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.Action == action {
			if task.State != "failed" || !strings.Contains(task.Message, "HTTP") {
				t.Fatalf("HTTP rejection did not settle task: %+v", task)
			}
			return
		}
	}
	t.Fatalf("missing %s task", action)
}

func TestPortalHTTP404ReleasesLockAndPreservesSettings(t *testing.T) {
	for _, truncated := range []bool{false, true} {
		t.Run(fmt.Sprintf("interrupted-body-%t", truncated), func(t *testing.T) {
			ctx := context.Background()
			service, db, response, node := nodeHTTPFixture(t)
			id := createRuleInstance(t, service, node.ID, 41)
			if err := db.SetBootSetting(ctx, id, "iso-mount", "original.iso"); err != nil {
				t.Fatal(err)
			}
			if err := db.SetBootSetting(ctx, id, "boot-order", "IDE"); err != nil {
				t.Fatal(err)
			}
			admin := master.Principal{Kind: "admin"}
			for _, operation := range []struct {
				action, path string
				input        map[string]any
			}{
				{"iso-mount", "/api/v1/update_iso_kvm", map[string]any{"iso": "rejected.iso"}},
				{"boot-order", "/api/v1/boot_order", map[string]any{"boot": "CD"}},
				{"password", "/api/v1/vhost/updatePawsswdVirtual", map[string]any{"password": "UnconfirmedSystemPass9!"}},
			} {
				response.set(operation.path, http.StatusNotFound, "404 page not found", truncated)
				if _, err := service.PortalOperation(ctx, admin, id, operation.action, operation.input); !errors.Is(err, master.ErrConflict) {
					t.Fatalf("HTTP404 %s returned %v", operation.action, err)
				}
				assertHTTPFailureTask(t, db, id, operation.action)
				instance, err := db.Instance(ctx, id)
				if err != nil || instance.MountedISO != "original.iso" || instance.BootMode != "IDE" {
					t.Fatalf("rejected operation changed settings: %+v %v", instance, err)
				}
				credentials, err := service.InstanceCredentials(ctx, admin, id)
				if err != nil || credentials.SystemPassword != "password-123" {
					t.Fatal("rejected operation changed stored system password")
				}
			}
			response.set("/api/v1/get_isolist_kvm", http.StatusNotFound, "404 page not found", truncated)
			result, err := service.PortalOperation(ctx, admin, id, "iso-list", nil)
			if err != nil || result["supported"] != false {
				t.Fatalf("missing ISO list route: %+v %v", result, err)
			}
			tasks, err := db.Tasks(ctx, id)
			if err != nil || len(tasks) != 4 {
				t.Fatalf("read-only ISO list created a task: %d %v", len(tasks), err)
			}
		})
	}
}

func TestNetworkIPHTTP404RestoresResourceReservations(t *testing.T) {
	ctx := context.Background()
	service, db, response, node := nodeHTTPFixture(t)
	id := createRuleInstance(t, service, node.ID, 42)
	resource, err := service.SaveResource(ctx, "public-ips", "", map[string]any{
		"ip": "192.0.2.43", "netmask": "255.255.255.0", "gateway": "192.0.2.1", "poolId": node.Options["ip_pool_id"],
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	resourceID := resource["id"].(string)
	before, err := db.Instance(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	response.set("/api/v1/vhost/updateIpsetVirtual", http.StatusNotFound, "404 page not found", true)
	task, err := service.ChangeInstanceIP(ctx, id, "add", resourceID)
	if err != nil || task.State != "failed" {
		t.Fatalf("HTTP404 IP addition: %+v %v", task, err)
	}
	assertHTTPFailureTask(t, db, id, "ip_add")
	after, err := db.Instance(ctx, id)
	if err != nil || !reflect.DeepEqual(after.Network, before.Network) {
		t.Fatal("rejected addition changed assigned addresses")
	}
	free, err := db.Resource(ctx, "public-ips", resourceID)
	if err != nil || free["pendingTask"] != nil || free["used"] == true || free["instanceId"] != nil {
		t.Fatalf("rejected addition retained IP reservation: %+v %v", free, err)
	}
	response.set("", 0, "", false)
	task, err = service.ChangeInstanceIP(ctx, id, "add", resourceID)
	if err != nil || task.State != "succeeded" {
		t.Fatalf("released address cannot be assigned: %+v %v", task, err)
	}
	assigned, err := db.Resource(ctx, "public-ips", resourceID)
	if err != nil {
		t.Fatal(err)
	}
	before, err = db.Instance(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"remove", "primary"} {
		path := "/api/v1/vhost/updateIpsetVirtual"
		if action == "primary" {
			path = "/api/v1/vhost/resetIPVirtual"
		}
		response.set(path, http.StatusNotFound, "404 page not found", true)
		task, err = service.ChangeInstanceIP(ctx, id, action, resourceID)
		if err != nil || task.State != "failed" {
			t.Fatalf("HTTP404 IP %s: %+v %v", action, task, err)
		}
		assertHTTPFailureTask(t, db, id, "ip_"+action)
		after, err = db.Instance(ctx, id)
		if err != nil || !reflect.DeepEqual(after.Network, before.Network) {
			t.Fatal("rejected IP change altered assigned addresses")
		}
		retained, err := db.Resource(ctx, "public-ips", resourceID)
		if err != nil || !reflect.DeepEqual(retained, assigned) {
			t.Fatalf("rejected IP change altered ownership: %+v %v", retained, err)
		}
	}
}

func TestNetworkRuleHTTP404PreservesConfirmedSteps(t *testing.T) {
	ctx := context.Background()
	service, db, response, node := nodeHTTPFixture(t)
	id := createRuleInstance(t, service, node.ID, 44)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	response.set("/api/v1/vhost/addPort", http.StatusNotFound, "404 page not found", true)
	task, err := service.AddInstanceNetworkRule(ctx, admin, id, definition)
	if err != nil || task.State != "failed" {
		t.Fatalf("rejected rule addition: %+v %v", task, err)
	}
	assertHTTPFailureTask(t, db, id, "rule_add")
	rules, err := db.NetworkRules(ctx, id)
	if err != nil || len(rules) != 0 {
		t.Fatalf("rejected addition retained port claim: %+v %v", rules, err)
	}
	response.set("", 0, "", false)
	task, err = service.AddInstanceNetworkRule(ctx, admin, id, definition)
	if err != nil || task.State != "succeeded" {
		t.Fatalf("port retry failed: %+v %v", task, err)
	}
	rules, err = db.NetworkRules(ctx, id)
	if err != nil || len(rules) != 1 {
		t.Fatalf("missing assigned rule: %+v %v", rules, err)
	}
	ruleID := rules[0].ID
	response.set("/api/v1/vhost/delPort", http.StatusNotFound, "404 page not found", true)
	task, err = service.RemoveInstanceNetworkRule(ctx, admin, id, ruleID)
	if err != nil || task.State != "failed" {
		t.Fatalf("rejected rule removal: %+v %v", task, err)
	}
	assertHTTPFailureTask(t, db, id, "rule_remove")
	rule, err := db.NetworkRule(ctx, id, ruleID)
	if err != nil || rule.State != "ready" {
		t.Fatalf("rejected removal lost existing rule: %+v %v", rule, err)
	}
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "")
	if err != nil || task.State != "failed" {
		t.Fatalf("rejected source removal: %+v %v", task, err)
	}
	assertHTTPFailureTask(t, db, id, "rule_reapply")
	rule, err = db.NetworkRule(ctx, id, ruleID)
	if err != nil || rule.State != "reapply_failed" {
		t.Fatalf("rejected source removal lost source: %+v %v", rule, err)
	}
	response.set("/api/v1/vhost/addPort", http.StatusNotFound, "404 page not found", true)
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "")
	if err != nil || task.State != "failed" {
		t.Fatalf("rejected target addition: %+v %v", task, err)
	}
	assertHTTPFailureTask(t, db, id, "rule_reapply")
	rule, err = db.NetworkRule(ctx, id, ruleID)
	if err != nil || rule.State != "inactive" || rule.TaskID != "" {
		t.Fatalf("confirmed removal lost after target rejection: %+v %v", rule, err)
	}
	response.mu.Lock()
	count := len(response.calls)
	response.mu.Unlock()
	response.set("", 0, "", false)
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "")
	if err != nil || task.State != "succeeded" {
		t.Fatalf("inactive target retry failed: %+v %v", task, err)
	}
	response.mu.Lock()
	defer response.mu.Unlock()
	if len(response.calls) != count+1 || response.calls[count] != "/api/v1/vhost/addPort" {
		t.Fatalf("retry repeated confirmed removal: %v", response.calls[count:])
	}
}

func TestPortalHTTPOutcomeMatchesNodeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, body, state string
		status            int
	}{
		{"legacy rejection over HTTP 501", `{"code":0,"msg":"guest rejected password"}`, "failed", http.StatusNotImplemented},
		{"legacy rejection over HTTP 200", `{"code":500,"msg":"guest rejected password"}`, "failed", http.StatusOK},
		{"unstructured proxy error", "upstream unavailable", "unknown", http.StatusBadGateway},
		{"success code with HTTP failure", `{"code":200}`, "unknown", http.StatusInternalServerError},
		{"invalid success response", "invalid response", "unknown", http.StatusOK},
		{"missing protocol code", `{"data":{}}`, "unknown", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service, db, response, node := nodeHTTPFixture(t)
			id := createRuleInstance(t, service, node.ID, 45)
			response.set("/api/v1/vhost/updatePawsswdVirtual", tc.status, tc.body, false)
			admin := master.Principal{Kind: "admin"}
			if _, err := service.PortalOperation(ctx, admin, id, "password", map[string]any{"password": "UnconfirmedSystemPass9!"}); !errors.Is(err, master.ErrConflict) {
				t.Fatalf("node failure returned %v", err)
			}
			tasks, err := db.Tasks(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var passwordTask master.Task
			for _, task := range tasks {
				if task.Action == "password" {
					passwordTask = task
				}
			}
			if passwordTask.State != tc.state {
				t.Fatalf("incorrect task evidence: %+v", passwordTask)
			}
			instance, err := db.Instance(ctx, id)
			if err != nil || (instance.BusyTask != "") != (tc.state == "unknown") {
				t.Fatalf("incorrect lock for %s result: %+v %v", tc.state, instance, err)
			}
			credentials, err := service.InstanceCredentials(ctx, admin, id)
			if err != nil || credentials.SystemPassword != "password-123" {
				t.Fatal("failed or unconfirmed response changed stored password")
			}
		})
	}
}
