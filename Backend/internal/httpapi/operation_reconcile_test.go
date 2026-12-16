package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"openqz/internal/master"
)

func TestExpiredUnknownRuleCanResumeItsReservedPlan(t *testing.T) {
	for _, operation := range []string{"add", "remove", "reapply-remove", "reapply-add"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			service, db, fake, node := ruleFixture(t)
			id := createRuleInstance(t, service, node.ID, 56)
			other := createRuleInstance(t, service, node.ID, 57)
			admin := master.Principal{Kind: "admin"}
			definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
			var task master.Task
			var err error
			var ruleID string
			if operation == "add" {
				fake.steps = []string{"unknown"}
			}
			task, err = service.AddInstanceNetworkRule(ctx, admin, id, definition)
			if err != nil {
				t.Fatal(err)
			}
			rules, _ := db.NetworkRules(ctx, id)
			ruleID = rules[0].ID
			switch operation {
			case "remove":
				fake.steps = []string{"unknown"}
				task, err = service.RemoveInstanceNetworkRule(ctx, admin, id, ruleID)
			case "reapply-remove":
				fake.steps = []string{"unknown"}
				task, err = service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "10081")
			case "reapply-add":
				fake.steps = []string{"", "unknown"}
				task, err = service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "10081")
			}
			if err != nil || task.State != "unknown" {
				t.Fatalf("uncertain operation: %+v %v", task, err)
			}
			var beforePlan master.NetworkRuleReapplyPlan
			if strings.HasPrefix(operation, "reapply-") {
				beforePlan, err = db.NetworkRuleReapplyPlan(ctx, task.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			service.Now = func() time.Time { return task.CreatedAt.Add(89 * time.Second) }
			if err = service.ReconcileShutdowns(ctx); err != nil {
				t.Fatal(err)
			}
			current, _ := db.Instance(ctx, id)
			if current.BusyTask != task.ID {
				t.Fatal("released rule before its deadline")
			}
			calls := len(fake.calls)
			service.Now = func() time.Time { return task.CreatedAt.Add(90 * time.Second) }
			if err = service.ReconcileShutdowns(ctx); err != nil {
				t.Fatal(err)
			}
			expired, _ := db.Task(ctx, task.ID)
			current, _ = db.Instance(ctx, id)
			if expired.State != "failed" || current.BusyTask != "" || len(fake.calls) != calls || !strings.Contains(expired.Message, task.Message) {
				t.Fatalf("expiry lost evidence or dispatched node request: %+v %+v", expired, current)
			}
			held := definition
			if operation == "reapply-add" {
				held.SourcePort = "10081"
			}
			if _, err = service.AddInstanceNetworkRule(ctx, admin, other, held); !errors.Is(err, master.ErrConflict) {
				t.Fatalf("expired endpoint became available: %v", err)
			}
			if strings.HasPrefix(operation, "reapply-") {
				afterPlan, _ := db.NetworkRuleReapplyPlan(ctx, task.ID)
				if !reflect.DeepEqual(afterPlan, beforePlan) {
					t.Fatal("expiry rewrote confirmed reapply steps")
				}
			}
			resumed, resumeErr := service.ReapplyInstanceNetworkRule(ctx, admin, id, ruleID, "")
			if resumeErr != nil || resumed.State != "succeeded" {
				t.Fatalf("reserved rule could not resume: %+v %v", resumed, resumeErr)
			}
			expected := 2
			if operation == "reapply-add" {
				expected = 1
			}
			if len(fake.calls) != calls+expected {
				t.Fatalf("resumed wrong phase: %v", fake.calls[calls:])
			}
			if operation == "reapply-add" && fake.calls[calls] != "port/true" {
				t.Fatal("repeated confirmed source removal")
			}
			rule, _ := db.NetworkRule(ctx, id, ruleID)
			if rule.State != "ready" || rule.TaskID != "" {
				t.Fatalf("resumed rule left a reservation owner: %+v", rule)
			}
			if strings.HasPrefix(operation, "reapply-") && rule.Rule.SourcePort != "10081" {
				t.Fatalf("resume changed its recorded target: %+v", rule)
			}
		})
	}
}

func TestUnknownPortalAndIPExpireThroughBackgroundReconciler(t *testing.T) {
	ctx := context.Background()
	service, db, response, node := nodeHTTPFixture(t)
	id := createRuleInstance(t, service, node.ID, 58)
	admin := master.Principal{Kind: "admin"}
	original, err := db.Instance(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	response.set("/api/v1/vhost/updatePawsswdVirtual", http.StatusBadGateway, "upstream unavailable", false)
	_, err = service.PortalOperation(ctx, admin, id, "password", map[string]any{"password": "UnconfirmedPass9!"})
	if !errors.Is(err, master.ErrConflict) {
		t.Fatal(err)
	}
	locked, _ := db.Instance(ctx, id)
	task, _ := db.Task(ctx, locked.BusyTask)
	service.Now = func() time.Time { return task.CreatedAt.Add(90 * time.Second) }
	if err = service.ReconcileShutdowns(ctx); err != nil {
		t.Fatal(err)
	}
	expired, _ := db.Task(ctx, task.ID)
	after, _ := db.Instance(ctx, id)
	credentials, _ := db.InstanceCredentials(ctx, id)
	if expired.State != "failed" || after.BusyTask != "" || credentials.SystemPassword != "password-123" || after.MountedISO != original.MountedISO || after.BootMode != original.BootMode {
		t.Fatalf("portal expiry: %+v %+v", expired, after)
	}
	resource, err := service.SaveResource(ctx, "public-ips", "", map[string]any{"ip": "192.0.2.59", "netmask": "255.255.255.0", "gateway": "192.0.2.1", "poolId": node.Options["ip_pool_id"]}, true)
	if err != nil {
		t.Fatal(err)
	}
	resourceID := resource["id"].(string)
	response.set("/api/v1/vhost/updateIpsetVirtual", http.StatusBadGateway, "upstream unavailable", false)
	task, err = service.ChangeInstanceIP(ctx, id, "add", resourceID)
	if err != nil || task.State != "unknown" {
		t.Fatalf("uncertain address addition: %+v %v", task, err)
	}
	reserved, _ := db.Resource(ctx, "public-ips", resourceID)
	service.Now = func() time.Time { return task.CreatedAt.Add(90 * time.Second) }
	if err = service.ReconcileShutdowns(ctx); err != nil {
		t.Fatal(err)
	}
	expired, _ = db.Task(ctx, task.ID)
	after, _ = db.Instance(ctx, id)
	retained, _ := db.Resource(ctx, "public-ips", resourceID)
	if expired.State != "failed" || after.BusyTask != "" || !reflect.DeepEqual(after.Network, original.Network) || !reflect.DeepEqual(retained, reserved) {
		t.Fatalf("IP expiry changed reserved resources: %+v %+v", expired, retained)
	}
	other := createRuleInstance(t, service, node.ID, 60)
	if _, err = service.ChangeInstanceIP(ctx, other, "add", resourceID); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("address held by expired operation was reassigned: %v", err)
	}
}

func TestExpiredUnknownIPCanRetryItsReservedPlan(t *testing.T) {
	for _, action := range []string{"add", "remove", "primary"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			service, db, response, node := nodeHTTPFixture(t)
			id := createRuleInstance(t, service, node.ID, 61)
			other := createRuleInstance(t, service, node.ID, 63)
			resource, err := service.SaveResource(ctx, "public-ips", "", map[string]any{"ip": "192.0.2.210", "netmask": "255.255.255.0", "gateway": "192.0.2.1", "poolId": node.Options["ip_pool_id"]}, true)
			if err != nil {
				t.Fatal(err)
			}
			resourceID := resource["id"].(string)
			if action != "add" {
				if task, err := service.ChangeInstanceIP(ctx, id, "add", resourceID); err != nil || task.State != "succeeded" {
					t.Fatalf("attach: %+v %v", task, err)
				}
			}
			original, _ := db.Instance(ctx, id)
			path := "/api/v1/vhost/updateIpsetVirtual"
			if action == "primary" {
				path = "/api/v1/vhost/resetIPVirtual"
			}
			response.set(path, http.StatusBadGateway, "upstream interrupted", false)
			first, err := service.ChangeInstanceIP(ctx, id, action, resourceID)
			if err != nil || first.State != "unknown" {
				t.Fatalf("initial uncertain request: %+v %v", first, err)
			}
			service.Now = func() time.Time { return first.CreatedAt.Add(90 * time.Second) }
			if err := service.ReconcileShutdowns(ctx); err != nil {
				t.Fatal(err)
			}
			failed, _ := db.Task(ctx, first.ID)
			if failed.State != "failed" {
				t.Fatalf("expiry: %+v", failed)
			}
			if _, err := service.ChangeInstanceIP(ctx, other, "add", resourceID); !errors.Is(err, master.ErrConflict) {
				t.Fatalf("another instance acquired reservation: %v", err)
			}
			if action != "add" {
				alternative := "remove"
				if action == alternative {
					alternative = "primary"
				}
				if _, err := service.ChangeInstanceIP(ctx, id, alternative, resourceID); !errors.Is(err, master.ErrConflict) {
					t.Fatalf("different operation acquired reservation: %v", err)
				}
			}
			response.set(path, http.StatusNotFound, "404 page not found", false)
			rejected, err := service.ChangeInstanceIP(ctx, id, action, resourceID)
			if err != nil || rejected.State != "failed" {
				t.Fatalf("retry rejection: %+v %v", rejected, err)
			}
			held, _ := db.Resource(ctx, "public-ips", resourceID)
			current, _ := db.Instance(ctx, id)
			if held["pendingTask"] != rejected.ID || current.BusyTask != "" || !reflect.DeepEqual(current.Network, original.Network) || !strings.Contains(rejected.Message, "HTTP 404") || !strings.Contains(rejected.Message, "未确认") {
				t.Fatalf("retry rejection released uncertain ownership: %+v %+v", rejected, held)
			}
			response.set("", 0, "", false)
			resumed, err := service.ChangeInstanceIP(ctx, id, action, resourceID)
			if err != nil || resumed.State != "succeeded" {
				t.Fatalf("identical retry failed: %+v %v", resumed, err)
			}
			held, _ = db.Resource(ctx, "public-ips", resourceID)
			current, _ = db.Instance(ctx, id)
			unchanged, _ := db.Task(ctx, first.ID)
			rejectedAgain, _ := db.Task(ctx, rejected.ID)
			if current.BusyTask != "" || held["pendingTask"] != nil || !reflect.DeepEqual(unchanged, failed) || !reflect.DeepEqual(rejectedAgain, rejected) {
				t.Fatalf("retry altered historical results or retained ownership: %+v %+v", current, held)
			}
			primary := current.Network["eth1"].(map[string]any)
			if action == "primary" && primary["ip"] != "192.0.2.210" {
				t.Fatalf("primary retry was not committed: %+v", primary)
			}
			if action == "remove" && held["used"] != false {
				t.Fatalf("remove retry retained ownership: %+v", held)
			}
			if action == "add" && held["instanceId"] != id {
				t.Fatalf("add retry lost ownership: %+v", held)
			}
		})
	}
}
