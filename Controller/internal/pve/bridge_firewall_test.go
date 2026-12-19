package pve

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestBridgeFirewallScopeReplayAndRemoval(t *testing.T) {
	f := firewallTest(t)
	f.cluster = false
	p := f.service.Platform.(*Provider)
	p.cfg.BridgeFirewall = true
	(*f.vm)["net0"] = "virtio=02:00:00:00:01:02,bridge=vmbr0"
	old := p.run
	var applied []string
	reject := false
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "nft" {
			return old(ctx, name, args...)
		}
		if reject {
			return nil, errors.New("rejected")
		}
		if len(args) != 1 {
			t.Fatal(args)
		}
		applied = append(applied, args[0])
		return nil, nil
	}
	if err := p.RestoreBridgeFirewall(context.Background(), f.service.Ledger); err != nil {
		t.Fatal(err)
	}
	if err := f.task(1, "create", allowWeb); err != nil {
		t.Fatal(err)
	}
	if err := f.task(2, "create", `{"id":10,"priority":10,"direction":"in","method":"drop","protocol":"ANY","port":"ANY","ip":"ANY"}`); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 2 || f.version != 0 {
		t.Fatal(applied)
	}
	batch := applied[1]
	for _, part := range []string{"table bridge oqz_27618ecafb354ceab7129c5e1eaacfef", "oifname \"tap200i0\"", "ip saddr 192.0.2.0/24", "tcp dport 443", "counter drop", "counter accept"} {
		if !strings.Contains(batch, part) {
			t.Fatalf("missing %q: %s", part, batch)
		}
	}
	if strings.Contains(batch, "flush ruleset") || strings.Index(batch, "counter drop") > strings.Index(batch, "counter accept") {
		t.Fatal(batch)
	}
	if err := p.RestoreBridgeFirewall(context.Background(), f.service.Ledger); err != nil || applied[len(applied)-1] != batch || len(applied) != 3 {
		t.Fatalf("replay %v %v", err, applied)
	}
	original := (*f.vm)["net0"]
	(*f.vm)["net0"] = "virtio=02:00:00:00:01:03,bridge=vmbr0"
	if err := p.RestoreBridgeFirewall(context.Background(), f.service.Ledger); err == nil || len(applied) != 3 {
		t.Fatal("replayed rules on replaced NIC")
	}
	(*f.vm)["net0"] = original
	reject = true
	if err := f.task(3, "delete", `{"id":9}`); err == nil {
		t.Fatal("kernel error treated as success")
	}
	reject = false
	if err := f.task(4, "delete", `{"id":9}`); err != nil || strings.Contains(applied[3], "tcp dport") {
		t.Fatalf("delete %v %v", err, applied)
	}
	if err := f.task(5, "delete", `{"id":10}`); err != nil || strings.Contains(applied[4], "hook") {
		t.Fatalf("cleanup %v %v", err, applied)
	}
}
