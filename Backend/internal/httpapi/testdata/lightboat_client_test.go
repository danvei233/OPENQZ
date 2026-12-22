package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	shared "xiaoheiplay/internal/app/shared"
	pb "xiaoheiplay/plugin/v1"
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
	if len(products) != 1 || products[0].MemoryGB != 4 || products[0].Price != 1990 {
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
	// Exercise the plugin's RPC contract too. An Empty response used to
	// make successful writes appear to have failed in the billing server.
	rpc := &automationServer{core: &coreServer{cfg: config{BaseURL: os.Getenv("OPENQZ_TEST_ENDPOINT"), APIKey: os.Getenv("OPENQZ_TEST_KEY"), TimeoutSec: 12}}}
	done := func(result *pb.OperationResult, err error) {
		t.Helper()
		check(err)
		if !result.GetOk() {
			t.Fatal("plugin did not confirm operation")
		}
	}
	done(rpc.Renew(ctx, &pb.RenewRequest{InstanceId: id, NextDueAtUnix: time.Now().AddDate(0, 2, 0).Unix()}))
	done(rpc.Shutdown(ctx, &pb.ShutdownRequest{InstanceId: id}))
	done(rpc.Start(ctx, &pb.StartRequest{InstanceId: id}))
	done(rpc.Reboot(ctx, &pb.RebootRequest{InstanceId: id}))
	done(rpc.Lock(ctx, &pb.LockRequest{InstanceId: id}))
	done(rpc.Unlock(ctx, &pb.UnlockRequest{InstanceId: id}))
	done(rpc.ResetPassword(ctx, &pb.ResetPasswordRequest{InstanceId: id, Password: "New-pass-123"}))
	cpu, bw := int32(4), int32(37)
	done(rpc.ElasticUpdate(ctx, &pb.ElasticUpdateRequest{InstanceId: id, Cpu: &cpu, BandwidthMbps: &bw}))
	info, e = c.GetHostInfo(ctx, id)
	check(e)
	if info.Bandwidth != 37 {
		t.Fatalf("billing bandwidth after resize: %d", info.Bandwidth)
	}
	done(rpc.AddFirewallRule(ctx, &pb.AddFirewallRuleRequest{InstanceId: id, Direction: "In", Method: "allowed", Port: "443", Protocol: "tcp", Ip: "0.0.0.0", Priority: 123}))
	rules, e := c.ListFirewallRules(ctx, id)
	check(e)
	if len(rules) != 1 || rules[0]["method"] != "allowed" || rules[0]["direction"] != "In" {
		t.Fatal(rules)
	}
	done(rpc.DeleteFirewallRule(ctx, &pb.DeleteFirewallRuleRequest{InstanceId: id, RuleId: toInt64(rules[0]["id"])}))
	check(c.AddFirewallRule(ctx, shared.AutomationFirewallRuleCreate{HostID: id, Direction: "Out", Method: "denied", Protocol: "all", IP: "192.0.2.0/24", Priority: 111}))
	rules, e = c.ListFirewallRules(ctx, id)
	check(e)
	if len(rules) != 1 || rules[0]["method"] != "denied" || rules[0]["direction"] != "Out" {
		t.Fatal(rules)
	}
	check(c.DeleteFirewallRule(ctx, id, toInt64(rules[0]["id"])))
	ports, e := c.FindPortCandidates(ctx, id, "")
	check(e)
	if len(ports) == 0 {
		t.Fatal("ports")
	}
	done(rpc.AddPortMapping(ctx, &pb.AddPortMappingRequest{InstanceId: id, Name: "app", Sport: fmt.Sprint(ports[0]), Dport: 8080}))
	mappings, e := c.ListPortMappings(ctx, id)
	check(e)
	var mapping int64
	for _, m := range mappings {
		if m["name"] == "app" {
			mapping = toInt64(m["id"])
		}
	}
	done(rpc.DeletePortMapping(ctx, &pb.DeletePortMappingRequest{InstanceId: id, MappingId: mapping}))
	done(rpc.CreateSnapshot(ctx, &pb.CreateSnapshotRequest{InstanceId: id}))
	snaps, e := c.ListSnapshots(ctx, id)
	check(e)
	if len(snaps) != 1 || toInt64(snaps[0]["state"]) != 2 {
		t.Fatal(snaps)
	}
	snap := toInt64(snaps[0]["id"])
	done(rpc.RestoreSnapshot(ctx, &pb.RestoreSnapshotRequest{InstanceId: id, SnapshotId: snap}))
	done(rpc.DeleteSnapshot(ctx, &pb.DeleteSnapshotRequest{InstanceId: id, SnapshotId: snap}))
	done(rpc.CreateBackup(ctx, &pb.CreateBackupRequest{InstanceId: id}))
	backups, e := c.ListBackups(ctx, id)
	check(e)
	if len(backups) != 1 || toInt64(backups[0]["state"]) != 2 {
		t.Fatal(backups)
	}
	backup := toInt64(backups[0]["id"])
	done(rpc.RestoreBackup(ctx, &pb.RestoreBackupRequest{InstanceId: id, BackupId: backup}))
	done(rpc.DeleteBackup(ctx, &pb.DeleteBackupRequest{InstanceId: id, BackupId: backup}))
	check(c.ResetOS(ctx, id, imgs[0].ImageID, "Test-pass-456"))
	done(rpc.Destroy(ctx, &pb.DestroyRequest{InstanceId: id}))
	if _, e = c.GetHostInfo(ctx, id); e == nil {
		t.Fatal("deleted instance still accessible")
	}
}
