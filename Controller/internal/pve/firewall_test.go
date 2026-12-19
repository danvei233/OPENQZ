package pve

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
)

const fwPath = "/nodes/test/qemu/200/firewall/"

type firewallFixture struct {
	service                        *hyperv.Service
	vm                             *config
	rules                          []config
	version                        int
	cluster, enabled, ignoreEnable bool
	swapNIC                        bool
}

func firewallTest(t *testing.T) *firewallFixture {
	t.Helper()
	p, m, c, _ := fixture(t)
	(*c)["net0"] = c.text("net0") + ",firewall=1"
	h := hyperv.Config{HostID: 2, Instances: []hyperv.Binding{{ID: m.ID, VMID: m.UUID, NICs: []hyperv.NICBinding{{ID: 12, MAC: "020000000102", Switch: "vmbr0"}}}}}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "acl.sqlite")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sql.Close() })
	ledger, err := hyperv.OpenLedger(db, h)
	if err != nil {
		t.Fatal(err)
	}
	f := &firewallFixture{service: &hyperv.Service{Config: h, Ledger: ledger, Platform: p}, vm: c, cluster: true, enabled: true, rules: []config{
		{"comment": "admin", "type": "in", "action": "DROP", "enable": 1, "proto": "tcp", "dport": "22"},
	}}
	original := p.run
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "pvesh" {
			t.Fatalf("unexpected %s %v", name, args)
		}
		path := args[1]
		digest := fmt.Sprintf("%040x", f.version)
		if args[0] == "get" {
			switch path {
			case "/cluster/firewall/options":
				return json.Marshal(config{"enable": f.cluster})
			case fwPath + "options":
				return json.Marshal(config{"enable": map[bool]int{true: 1}[f.enabled]})
			case fwPath + "rules":
				for i, rule := range f.rules {
					rule["pos"], rule["digest"] = i, digest
				}
				return json.Marshal(f.rules)
			}
			return original(ctx, name, args...)
		}
		f.version++
		opts := config{}
		for i := 2; i < len(args); i += 2 {
			opts[strings.TrimPrefix(args[i], "--")] = args[i+1]
		}
		if args[0] == "create" && path == fwPath+"rules" {
			if opts["enable"] != "0" {
				t.Fatal("new rule can shadow admin rules before its position is verified")
			}
			opts["enable"] = 0
			f.rules = slices.Insert(f.rules, 0, opts)
			return nil, nil
		}
		pos, err := strconv.Atoi(strings.TrimPrefix(path, fwPath+"rules/"))
		if err != nil || opts["digest"] != digest || pos < 0 || pos >= len(f.rules) || f.rules[pos]["comment"] == "admin" {
			t.Fatalf("foreign or stale mutation %v", args)
		}
		switch {
		case args[0] == "delete":
			f.rules = slices.Delete(f.rules, pos, pos+1)
		case args[0] == "set" && opts["moveto"] != nil:
			before, _ := strconv.Atoi(opts.text("moveto"))
			rule := f.rules[pos]
			f.rules = slices.Delete(f.rules, pos, pos+1)
			if before > pos {
				before--
			}
			f.rules = slices.Insert(f.rules, before, rule)
		case args[0] == "set" && opts["enable"] == "1":
			if !f.ignoreEnable {
				f.rules[pos]["enable"] = 1
			}
			if f.swapNIC {
				(*c)["net1"] = "virtio=02:00:00:00:01:ff,bridge=vmbr0,firewall=1"
			}
		default:
			t.Fatalf("unexpected mutation %v", args)
		}
		return nil, nil
	}
	return f
}

func (f *firewallFixture) task(id host.ID, action, params string) error {
	_, err := f.service.Execute(context.Background(), hyperv.Request{InstanceID: 44, TaskID: id, Action: "firewall." + action, Params: json.RawMessage(params)})
	return err
}

const allowWeb = `{"id":9,"priority":200,"direction":"in","method":"accept","protocol":"TCP","port":"443","ip":"192.0.2.3/24"}`

func TestFirewallOrderAndOwnership(t *testing.T) {
	f := firewallTest(t)
	if err := f.task(1, "create", allowWeb); err != nil {
		t.Fatal(err)
	}
	if err := f.task(2, "create", `{"id":10,"priority":10,"direction":"in","method":"drop","protocol":"ANY","port":"ANY","ip":"ANY"}`); err != nil {
		t.Fatal(err)
	}
	if len(f.rules) != 3 || f.rules[0]["comment"] != "admin" || f.rules[1]["action"] != "DROP" || f.rules[1]["source"] != nil || f.rules[1]["proto"] != nil || f.rules[1]["dport"] != nil {
		t.Fatalf("wrong order or wildcard handling: %v", f.rules)
	}
	web := f.rules[2]
	if web["enable"] != 1 || web["type"] != "in" || web["action"] != "ACCEPT" || web["source"] != "192.0.2.0/24" || web["proto"] != "tcp" || web["dport"] != "443" || web["iface"] != "net0" {
		t.Fatalf("wrong rule: %v", web)
	}
	web["sport"] = "123"
	if err := f.task(3, "delete", `{"id":9}`); err == nil || len(f.rules) != 3 {
		t.Fatalf("deleted externally changed rule: %v %v", err, f.rules)
	}
	delete(web, "sport")
	if err := f.task(4, "delete", `{"id":9}`); err != nil || len(f.rules) != 2 || f.rules[1]["action"] != "DROP" {
		t.Fatalf("deleting moved rule: %v %v", err, f.rules)
	}
}

func TestFirewallRefusesInactiveRules(t *testing.T) {
	for _, test := range []string{"cluster", "vm", "net", "readback"} {
		t.Run(test, func(t *testing.T) {
			f := firewallTest(t)
			switch test {
			case "cluster":
				f.cluster = false
			case "vm":
				f.enabled = false
			case "net":
				(*f.vm)["net0"] = "virtio=02:00:00:00:01:02,bridge=vmbr0"
			case "readback":
				f.ignoreEnable = true
			}
			err := f.task(1, "create", allowWeb)
			if test == "cluster" && (err == nil || !strings.Contains(err.Error(), "数据中心")) {
				t.Fatalf("missing cluster configuration path: %v", err)
			}
			if err == nil || !strings.Contains(err.Error(), "防火墙") || len(f.rules) != 1 || (test != "readback" && f.version != 0) || (test == "readback" && f.version == 0) {
				t.Fatalf("err=%v version=%d rules=%v", err, f.version, f.rules)
			}
		})
	}
}

func TestFirewallPreservesForeignPrecedence(t *testing.T) {
	f := firewallTest(t)
	f.rules[0]["comment"] = "1: allow management access"
	if err := f.task(1, "create", `{"id":11,"priority":10,"direction":"out","method":"drop","protocol":"ICMP","port":"ANY","ip":"2001:db8::1"}`); err != nil {
		t.Fatal(err)
	}
	if len(f.rules) != 2 || f.rules[0]["comment"] != "1: allow management access" || f.rules[1]["proto"] != "ipv6-icmp" || f.rules[1]["type"] != "out" || f.rules[1]["dest"] != "2001:db8::1" || f.rules[1]["source"] != nil {
		t.Fatalf("wrong precedence or egress rule: %v", f.rules)
	}
}

func TestFirewallRollsBackOnReplacedNIC(t *testing.T) {
	f := firewallTest(t)
	(*f.vm)["net1"] = "virtio=02:00:00:00:01:03,bridge=vmbr0,firewall=1"
	b := &f.service.Config.Instances[0]
	b.NICs = append(b.NICs, hyperv.NICBinding{ID: 13, MAC: "020000000103", Switch: "vmbr0"})
	f.swapNIC = true
	if err := f.task(1, "create", allowWeb); err == nil || f.version == 0 || len(f.rules) != 1 || f.rules[0]["comment"] != "admin" {
		t.Fatalf("partial or unintended ACL left on VM: %v %v", err, f.rules)
	}
}
