package hyperv

import (
	"context"
	"errors"
	"openqz/domain"
	"slices"
	"testing"
)

type poolRouter struct{ Router }

type legacyRouter struct {
	Router
	rules []Rule
}

func (r legacyRouter) List(context.Context) ([]Rule, error) { return r.rules, nil }
func (r legacyRouter) Replace(_ context.Context, old, want Rule) (Rule, error) {
	if r.rules[1] != old {
		return Rule{}, domain.ErrRouterRuleChanged
	}
	r.rules[1] = want
	return want, nil
}
func TestLegacyPairAndEdit(t *testing.T) {
	c, l := fixture(t)
	c.ForwardPortStart, c.ForwardPortEnd = 20000, 45000
	c.VsockPortStart, c.VsockPortEnd = 20000, 45000
	r := legacyRouter{rules: []Rule{{ID: "10"}, {ID: "11", External: "10008", Internal: "22", IP: "192.168.9.20"}}}
	s := Service{Config: c, Ledger: l, Router: r}
	row := mapping{ID: 5, AttachmentID: 30, Rule: r.rules[1]}
	if _, err := s.pairedPort(row); !errors.Is(err, domain.ErrMappingRange) {
		t.Fatal(err)
	}
	row.LegacyPort = 10008
	if p, err := s.pairedPort(row); err != nil || p != 10008 {
		t.Fatal(p, err)
	}
	if err := l.db.Create(&mappingRow{c.HostID, 100, 5, string(marshal(row))}).Error; err != nil {
		t.Fatal(err)
	}
	req := Request{Action: "nat.update", Params: marshal(map[string]int{"id": 5, "internalPort": 23})}
	if _, err := s.nat(context.Background(), c.Instances[0], req); err != nil || r.rules[1].Internal != "23" {
		t.Fatal(err)
	}
	r.rules[1].IP = "192.168.9.21"
	if _, err := s.nat(context.Background(), c.Instances[0], req); !errors.Is(err, domain.ErrRouterRuleChanged) {
		t.Fatal(err)
	}
}

func (poolRouter) List(context.Context) ([]Rule, error) {
	return []Rule{{ID: "1", External: "22,2998-3001,3001", Label: "legacy"}, {ID: "2", External: "3001-3002", Label: "OQZ-4-1-1"}}, nil
}
func TestHostSettingsKeepRegisteredPortPairs(t *testing.T) {
	c, l := fixture(t)
	c.ForwardPortStart, c.ForwardPortEnd = 3000, 3005
	c.VsockPortStart, c.VsockPortEnd = 5000, 5005
	s := Service{Config: c, Ledger: l}
	row := mapping{ID: 5, Rule: Rule{External: "3004"}}
	if err := l.db.Create(&mappingRow{c.HostID, 100, 5, string(marshal(row))}).Error; err != nil {
		t.Fatal(err)
	}
	next := c
	next.ForwardPortEnd, next.VsockPortEnd = 3003, 5003
	if s.CheckPortPairs(context.Background(), next) == nil {
		t.Fatal("removed an occupied port")
	}
	next.ForwardPortEnd, next.VsockPortEnd = 3010, 5010
	if err := s.CheckPortPairs(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	next.VsockPortStart, next.VsockPortEnd = 5010, 5020
	if s.CheckPortPairs(context.Background(), next) == nil {
		t.Fatal("changed a reserved pair")
	}
}

func TestDashboardAndPickerSharePortUsage(t *testing.T) {
	c, l := fixture(t)
	c.ForwardPortStart, c.ForwardPortEnd = 3000, 3005
	c.VsockPortStart, c.VsockPortEnd = 5000, 5005
	s := Service{Config: c, Ledger: l, Router: poolRouter{}}
	missing := mapping{ID: 5, Rule: Rule{ID: "3", External: "3004"}}
	if err := l.db.Create(&mappingRow{c.HostID, 100, 5, string(marshal(missing))}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := s.forwardPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ports := result.(map[string]any)["occupied"].([]int); !slices.Equal(ports, []int{3000, 3001, 3002, 3004}) {
		t.Fatal(ports)
	}
	inventory, err := s.mappingInventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	data := inventory.(map[string]any)
	if data["occupiedCount"] != 4 || data["localCount"] != 1 || data["peerCount"] != 2 || data["externalCount"] != 1 {
		t.Fatal(data)
	}
}
