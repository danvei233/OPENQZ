package managednode

import (
	"context"
	"testing"

	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type firewallHub struct {
	recordingHub
	keys []string
}

func (h *firewallHub) Submit(ctx context.Context, hostID int64, scope, key string, op hostwire.Operation) (hostcontrol.Task, error) {
	h.keys = append(h.keys, key)
	return h.recordingHub.Submit(ctx, hostID, scope, key, op)
}

func TestFirewallRetryAfterAdminRestoresRule(t *testing.T) {
	h := &firewallHub{}
	client := Client{Hub: h}
	instance := master.Instance{ControllerHostID: 10, ControllerInstanceID: 100}
	for _, id := range []string{"110", "110", "111"} {
		rule := master.NetworkRule{Kind: "firewall", ControllerRuleID: "55", ControllerTaskID: id}
		if err := client.ApplyNetworkRule(t.Context(), master.Node{}, instance, rule, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.keys) != 3 || h.keys[0] != h.keys[1] || h.keys[0] == h.keys[2] {
		t.Fatalf("only submissions of the same master task should share a receipt: %v", h.keys)
	}
}
