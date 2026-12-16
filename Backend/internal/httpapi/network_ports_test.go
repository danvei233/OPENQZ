package httpapi_test

import (
	"context"
	"reflect"
	"testing"

	"openqz/internal/master"
)

func TestNetworkAvailablePortsRespectRangeClaimsAndNames(t *testing.T) {
	ctx := context.Background()
	service, db, _, node := ruleFixture(t)
	node.Options["min_port"], node.Options["max_port"], node.Options["no_port"] = 10080, 10084, "10081,10083"
	if err := db.UpdateNode(ctx, node); err != nil {
		t.Fatal(err)
	}
	instance := createRuleInstance(t, service, node.ID, 26)
	admin := master.Principal{Kind: "admin"}
	ports, err := service.AvailableInstancePorts(ctx, admin, instance, "08", 5)
	if err != nil || !reflect.DeepEqual(ports, []string{"10080", "10082", "10084"}) {
		t.Fatalf("range/filter/denied: %v %v", ports, err)
	}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, master.NetworkRule{Kind: "port", Name: "SSH 服务", DestinationPort: "22"}); err != nil {
		t.Fatal(err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	if len(rules) != 1 || rules[0].Rule.Name != "SSH 服务" || rules[0].Rule.SourcePort != "10080" {
		t.Fatalf("automatic allocation lost definition: %+v", rules)
	}
	ports, err = service.AvailableInstancePorts(ctx, admin, instance, "", 1)
	if err != nil || !reflect.DeepEqual(ports, []string{"10082"}) {
		t.Fatalf("occupied endpoint still suggested: %v %v", ports, err)
	}
}
