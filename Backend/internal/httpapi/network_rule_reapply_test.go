package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"openqz/internal/master"
)

func TestNetworkRuleReapplyPersistsStepsAndRetries(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	instance := createRuleInstance(t, service, node.ID, 20)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, definition); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	id := rules[0].ID
	fake.steps = []string{"reject"}
	task, err := service.ReapplyInstanceNetworkRule(ctx, admin, instance, id, "")
	if err != nil || task.State != "failed" {
		t.Fatalf("remove rejection: %+v %v", task, err)
	}
	rule, _ := db.NetworkRule(ctx, instance, id)
	if rule.State != "reapply_failed" || rule.NodeID != node.ID {
		t.Fatalf("source was lost: %+v", rule)
	}
	fake.steps = []string{"", "reject"}
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, instance, id, "")
	if err != nil || task.State != "failed" {
		t.Fatalf("add rejection: %+v %v", task, err)
	}
	rule, _ = db.NetworkRule(ctx, instance, id)
	if rule.State != "inactive" || rule.TaskID != "" {
		t.Fatalf("confirmed removal was lost: %+v", rule)
	}
	before := len(fake.calls)
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, instance, id, "")
	if err != nil || task.State != "succeeded" {
		t.Fatalf("retry target add: %+v %v", task, err)
	}
	if len(fake.calls) != before+1 || fake.calls[before] != "port/true" {
		t.Fatalf("retry performed a duplicate remove: %v", fake.calls[before:])
	}
	rule, _ = db.NetworkRule(ctx, instance, id)
	current, _ := db.Instance(ctx, instance)
	if rule.State != "ready" || current.BusyTask != "" {
		t.Fatalf("retry did not settle state: %+v %+v", rule, current)
	}
}

func TestNetworkRuleReapplyUnknownStepIsNotRepeated(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	instance := createRuleInstance(t, service, node.ID, 21)
	admin := master.Principal{Kind: "admin"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	id := rules[0].ID
	fake.steps = []string{"unknown"}
	task, err := service.ReapplyInstanceNetworkRule(ctx, admin, instance, id, "")
	if err != nil || task.State != "unknown" || !strings.Contains(task.Message, "移除原规则") {
		t.Fatalf("uncertain source remove: %+v %v", task, err)
	}
	plan, _ := db.NetworkRuleReapplyPlan(ctx, task.ID)
	if plan.Phase != "remove" || plan.SourceLocation.URL != node.URL {
		t.Fatalf("source evidence missing: %+v", plan)
	}
	if _, err := service.ReapplyInstanceNetworkRule(ctx, admin, instance, id, ""); !errors.Is(err, master.ErrConflict) || len(fake.calls) != 2 {
		t.Fatalf("uncertain source removal allowed another host mutation: %v %v", fake.calls, err)
	}
}

func TestMigrationReappliesRulesAndRetainsSourceOnConflict(t *testing.T) {
	ctx := context.Background()
	service, db, fake, source := ruleFixture(t)
	target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://target.local:8000", APIKey: "test", Options: map[string]any{"forward_url": "http://target-forward.local:8000"}})
	if err != nil {
		t.Fatal(err)
	}
	first := createRuleInstance(t, service, source.ID, 22)
	second := createRuleInstance(t, service, target.ID, 23)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	for _, id := range []string{first, second} {
		if _, err := service.AddInstanceNetworkRule(ctx, admin, id, definition); err != nil {
			t.Fatal(err)
		}
	}
	before := len(fake.calls)
	task, err := service.Migrate(ctx, admin, first, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, first)
	rule := rules[0]
	current, _ := db.Instance(ctx, first)
	if current.NodeID != target.ID || rule.NodeID != source.ID || rule.State != "needs_reapply" || rule.Message == "" {
		t.Fatalf("conflict did not retain actual source: %+v %+v", current, rule)
	}
	if len(fake.calls) != before {
		t.Fatalf("conflicting target touched source: %v", fake.calls[before:])
	}
	task, err = service.ReapplyInstanceNetworkRule(ctx, admin, first, rule.ID, "10081")
	if err != nil || task.State != "succeeded" {
		t.Fatalf("repair target port: %+v %v", task, err)
	}
	if fake.locations[before] != source.URL+"/false/10080" || fake.locations[before+1] != target.URL+"/true/10081" {
		t.Fatalf("wrong source/target endpoint: %v", fake.locations[before:])
	}
	rule, _ = db.NetworkRule(ctx, first, rule.ID)
	if rule.NodeID != target.ID || rule.Rule.SourcePort != "10081" || rule.State != "ready" {
		t.Fatalf("target state not committed: %+v", rule)
	}
	third := createRuleInstance(t, service, source.ID, 24)
	if _, err := service.AddInstanceNetworkRule(ctx, admin, third, definition); err != nil {
		t.Fatalf("source port not released: %v", err)
	}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, second, master.NetworkRule{Kind: "port", SourcePort: "10081", DestinationPort: "80"}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("target port reservation missing: %v", err)
	}
}

func TestMigrationAutomaticallyReappliesMatchingRules(t *testing.T) {
	ctx := context.Background()
	service, db, fake, source := ruleFixture(t)
	target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://target.local:8000", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	instance := createRuleInstance(t, service, source.ID, 25)
	admin := master.Principal{Kind: "admin"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}); err != nil {
		t.Fatal(err)
	}
	task, err := service.Migrate(ctx, admin, instance, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	if rules[0].State != "ready" || rules[0].NodeID != target.ID {
		t.Fatalf("automatic reapply: %+v", rules)
	}
	before := len(fake.calls)
	if err := service.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != before {
		t.Fatal("duplicate callback dispatched settled rules")
	}
	fake.steps = []string{"reject"}
	results, err := service.ReapplyNodeNetworkRules(ctx, admin, target.ID)
	if err != nil || len(results) != 1 || results[0].Task.State != "failed" {
		t.Fatalf("node retry omitted actual failure: %+v %v", results, err)
	}
}

func TestUncertainMigrationRuleRemovalReservesBothEndpoints(t *testing.T) {
	ctx := context.Background()
	service, db, fake, source := ruleFixture(t)
	target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://target.local:8000", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	instance := createRuleInstance(t, service, source.ID, 29)
	sourceOther := createRuleInstance(t, service, source.ID, 30)
	targetOther := createRuleInstance(t, service, target.ID, 31)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, definition); err != nil {
		t.Fatal(err)
	}
	task, err := service.Migrate(ctx, admin, instance, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	fake.steps = []string{"unknown"}
	if err := service.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	if rules[0].State != "reapplying" || rules[0].TaskID == "" {
		t.Fatalf("uncertain migration rule: %+v", rules)
	}
	for _, id := range []string{sourceOther, targetOther} {
		if _, err := service.AddInstanceNetworkRule(ctx, admin, id, definition); !errors.Is(err, master.ErrConflict) {
			t.Fatalf("uncertain endpoint claim released for %s: %v", id, err)
		}
	}

}
