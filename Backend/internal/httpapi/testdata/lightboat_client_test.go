package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	shared "xiaoheiplay/internal/app/shared"
)

func TestOpenQZ(t *testing.T) {
	ctx := context.Background()
	c := NewClient(os.Getenv("OPENQZ_TEST_ENDPOINT"), os.Getenv("OPENQZ_TEST_KEY"), 12*time.Second)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	lines, e := c.ListLines(ctx)
	check(e)
	if len(lines) != 1 || lines[0].Name != "Test line" {
		t.Fatalf("lines %+v", lines)
	}
	line := lines[0].ID
	areas, e := c.ListAreas(ctx)
	check(e)
	if len(areas) != 1 {
		t.Fatal(areas)
	}
	imgs, e := c.ListImages(ctx, line)
	check(e)
	if len(imgs) != 1 || imgs[0].ImageID <= 0 {
		t.Fatal(imgs)
	}
	products, e := c.ListProducts(ctx, line)
	check(e)
	if len(products) != 1 || products[0].MemoryGB != 4 {
		t.Fatal(products)
	}
	found, e := c.ListHostSimple(ctx, "vm-1")
	check(e)
	if len(found) > 0 {
		t.Fatal("partial match could adopt vm-10")
	}
	created, e := c.CreateHost(ctx, shared.AutomationCreateHostRequest{HostName: "vm-1", LineID: line, OS: imgs[0].Name, CPU: 2, MemoryGB: 4, DiskGB: 20, Bandwidth: 30, PortNum: 5, SysPwd: "System-1234", ExpireTime: time.Now().AddDate(0, 1, 0)})
	check(e)
	id := created.HostID
	if id <= 0 {
		t.Fatal("missing host ID")
	}
	found, e = c.ListHostSimple(ctx, "vm-1")
	check(e)
	if len(found) != 1 || found[0].ID != id {
		t.Fatal(found)
	}
	info, e := c.GetHostInfo(ctx, id)
	check(e)
	if info.HostID != id || info.HostName != "vm-1" || info.MemoryGB != 4 || info.PanelPassword == "" || info.OSPassword != "System-1234" || info.Bandwidth != 30 || info.State != 2 {
		t.Fatalf("wrong host data: %d %s %d %d %d", info.HostID, info.HostName, info.MemoryGB, info.Bandwidth, info.State)
	}
	panel, e := c.GetPanelURL(ctx, info.HostName, info.PanelPassword)
	check(e)
	if !strings.Contains(panel, "/#lightboat=") {
		t.Fatal("panel location")
	}
	vnc, e := c.GetVNCURL(ctx, id)
	check(e)
	if !strings.Contains(vnc, "/#lightboat=") {
		t.Fatal("VNC location")
	}
	stats, e := c.GetMonitor(ctx, id)
	check(e)
	if stats.CPUPercent != 13 || stats.BytesIn != 55 {
		t.Fatal(stats)
	}
	check(c.RenewHost(ctx, id, time.Now().AddDate(0, 2, 0)))
	check(c.ShutdownHost(ctx, id))
	check(c.StartHost(ctx, id))
	check(c.RebootHost(ctx, id))
	check(c.LockHost(ctx, id))
	check(c.UnlockHost(ctx, id))
	check(c.ResetOSPassword(ctx, id, "New-pass-123"))
	cpu := 4
	check(c.ElasticUpdate(ctx, shared.AutomationElasticUpdateRequest{HostID: id, CPU: &cpu}))
	check(c.AddFirewallRule(ctx, shared.AutomationFirewallRuleCreate{HostID: id, Direction: "in", Method: "accept", Port: "443", Protocol: "TCP", IP: "ANY", Priority: 123}))
	rules, e := c.ListFirewallRules(ctx, id)
	check(e)
	if len(rules) != 1 {
		t.Fatal(rules)
	}
	check(c.DeleteFirewallRule(ctx, id, toInt64(rules[0]["id"])))
	ports, e := c.FindPortCandidates(ctx, id, "")
	check(e)
	if len(ports) == 0 {
		t.Fatal("ports")
	}
	check(c.AddPortMapping(ctx, shared.AutomationPortMappingCreate{HostID: id, Name: "app", Sport: fmt.Sprint(ports[0]), Dport: 8080}))
	mappings, e := c.ListPortMappings(ctx, id)
	check(e)
	var mapping int64
	for _, m := range mappings {
		if m["name"] == "app" {
			mapping = toInt64(m["id"])
		}
	}
	check(c.DeletePortMapping(ctx, id, mapping))
	check(c.CreateSnapshot(ctx, id))
	snaps, e := c.ListSnapshots(ctx, id)
	check(e)
	if len(snaps) != 1 {
		t.Fatal(snaps)
	}
	snap := toInt64(snaps[0]["id"])
	check(c.RestoreSnapshot(ctx, id, snap))
	check(c.DeleteSnapshot(ctx, id, snap))
	check(c.CreateBackup(ctx, id))
	backups, e := c.ListBackups(ctx, id)
	check(e)
	if len(backups) != 1 {
		t.Fatal(backups)
	}
	backup := toInt64(backups[0]["id"])
	check(c.RestoreBackup(ctx, id, backup))
	check(c.DeleteBackup(ctx, id, backup))
	check(c.ResetOS(ctx, id, imgs[0].ImageID, "Test-pass-456"))
	check(c.DeleteHost(ctx, id))
	if _, e = c.GetHostInfo(ctx, id); e == nil {
		t.Fatal("deleted instance still accessible")
	}
}
