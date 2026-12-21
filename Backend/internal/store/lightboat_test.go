package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
	"openqz/internal/legacyqz"
	"openqz/internal/lightboat"
	"openqz/internal/managednode"
	"openqz/internal/master"
)

type billingHub struct{ managednode.HostHub }

func (billingHub) CheckPlacement(context.Context, int64, string, string) error { return nil }
func (billingHub) Query(_ context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	data := map[string]string{
		"media.list":      `{"items":[{"id":5,"kind":"image","generation":1,"name":"windows11-guest.vhdx","virtualSize":42949672960,"guestOs":"windows","systemId":"windows11","displayName":"Windows 11"}]}`,
		"storage.pools":   `[{"poolId":5,"poolName":"数据盘","available":123},{"poolId":6,"poolName":"系统盘","available":456}]`,
		"network.catalog": `[{"id":11,"role":"nat","natPool":"10.32.1.0/24","gateway":"10.32.1.1"}]`,
	}[op.Action]
	if host != 1 || data == "" {
		return hostwire.Outcome{}, fmt.Errorf("unexpected %d %s", host, op.Action)
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(data)}, nil
}

type multiPoolHub struct{ billingHub }

func (m multiPoolHub) Query(ctx context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if op.Action != "storage.pools" {
		return m.billingHub.Query(ctx, host, op)
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`[
		{"poolId":1,"poolName":"系统盘","kind":"backup","available":999},
		{"poolId":2,"poolName":"SSD","kind":"data","available":999},
		{"poolId":3,"poolName":"系统盘","kind":"system","available":50},
		{"poolId":4,"poolName":"NVMe","kind":"system","available":10},
		{"poolId":4,"poolName":"NVMe","kind":"system","available":100}
	]`)}, nil
}

func TestBillingPicksBestSystemLocationByRole(t *testing.T) {
	client := &managednode.Client{Hub: multiPoolHub{}}
	if id, _, _, err := client.BillingPlacement(t.Context(), 1, "nat"); err != nil || id != 4 {
		t.Fatalf("got pool %d, want 4: %v", id, err)
	}
}

func TestLightboatManagedProvision(t *testing.T) {
	ctx := t.Context()
	db, e := Open("sqlite", filepath.Join(t.TempDir(), "managed.db"), make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	hosts, e := db.HostControl()
	if e != nil {
		t.Fatal(e)
	}
	if e = db.db.Create(&managedHost{ID: 1, NodeID: 31, Platform: "hyperv", LineID: 41, Name: "test"}).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.SaveResource(ctx, "lines", "41", map[string]any{"name": "line"}, true); e != nil {
		t.Fatal(e)
	}
	if e = db.AddNode(ctx, master.Node{ID: "31", Type: "hyperv", Name: "test", URL: "https://example.test", Options: map[string]any{"line_id": "41"}}); e != nil {
		t.Fatal(e)
	}
	client := &managednode.Client{Hub: billingHub{}}
	svc, e := lightboat.New(ctx, master.New(db, client), db, hosts, client)
	if e != nil {
		t.Fatal(e)
	}
	f := url.Values{"line_id": {"41"}}
	rows, e := svc.Execute(ctx, "mirror_image", f)
	if e != nil {
		t.Fatal(e)
	}
	images := rows.([]map[string]any)
	if len(images) != 1 {
		t.Fatal(images)
	}
	f.Set("os", images[0]["name"].(string))
	f.Set("host_name", "managed-vm")
	f.Set("memory", "4")
	f.Set("cpu", "2")
	f.Set("port_num", "4")
	f.Set("expire_time", time.Now().AddDate(0, 1, 0).Format(time.DateTime))
	f.Set("request_id", "order-abc-001")
	type submission struct {
		data any
		err  error
	}
	replies := make(chan submission, 4)
	for range cap(replies) {
		go func() { data, e := svc.Execute(ctx, "create_host", f); replies <- submission{data, e} }()
	}
	first := <-replies
	if first.err != nil {
		t.Fatal(first.err)
	}
	data := first.data
	receipt := data.(map[string]any)
	for n := 1; n < cap(replies); n++ {
		reply := <-replies
		if reply.err != nil || reply.data.(map[string]any)["task_id"] != receipt["task_id"] {
			t.Fatalf("concurrent retry: %v, %v", reply.data, reply.err)
		}
	}
	byRequest, err := svc.Execute(ctx, "task_info", url.Values{"request_id": {"order-abc-001"}})
	if err != nil || byRequest.(map[string]any)["task_id"] != receipt["task_id"] {
		t.Fatalf("lost reply lookup: %v %v", byRequest, err)
	}
	if receipt["state"] != "pending" || receipt["task_id"] == nil {
		t.Fatalf("no task receipt: %v", receipt)
	}
	restarted, err := lightboat.New(ctx, master.New(db, client), db, hosts, client)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := restarted.Execute(ctx, "create_host", f)
	if err != nil || repeated.(map[string]any)["task_id"] != receipt["task_id"] || repeated.(map[string]any)["host_id"] != receipt["host_id"] {
		t.Fatalf("duplicate create: %v %v", repeated, err)
	}
	f.Set("cpu", "3")
	if _, err := restarted.Execute(ctx, "create_host", f); err == nil {
		t.Fatal("request_id reused for another order")
	}
	i, e := svc.Instance(ctx, url.Values{"host_id": {fmt.Sprint(data.(map[string]any)["host_id"])}})
	if e != nil {
		t.Fatal(e)
	}
	options := i.Network["_qz_creation_options"].(map[string]any)
	if i.ControllerHostID != 1 || i.OS != "windows11-guest.vhdx" || i.OSType != "windows" || fmt.Sprint(options["managed_pool_id"]) != "6" || fmt.Sprint(options["managed_network_id"]) != "11" || i.BusyTask == "" {
		t.Fatalf("wrong placement: %d %s %s %v %v", i.ControllerHostID, i.OS, i.OSType, options["managed_pool_id"], options["managed_network_id"])
	}
}
func TestLightboatLegacyNumbers(t *testing.T) {
	for _, restore := range []bool{false, true} {
		ctx := context.Background()
		dsn := filepath.Join(t.TempDir(), "legacy.db")
		key := make([]byte, 32)
		repo, e := Open("sqlite", dsn, key)
		if e != nil {
			t.Fatal(e)
		}
		tables := archivedPortFixture()
		tables["host_vps"] = append(tables["host_vps"], map[string]string{"id": "30", "is_delete": "1"})
		tables["servers_line"] = []map[string]string{{"id": "92", "line_name": "Test line"}}
		tables["servers_node"][0]["line_id"] = "92"
		report := &legacyqz.Report{}
		batch, e := legacyqz.Prepare(tables, report)
		if e != nil {
			t.Fatal(e)
		}
		if restore {
			batch.ExternalIDs = nil
		}
		if e = repo.ImportLegacy(ctx, batch, report); e != nil {
			t.Fatal(e)
		}
		if restore {
			if _, e = repo.LightboatIDs(ctx); e == nil {
				t.Fatal("missing billing IDs should disable access")
			}
			repo.Close()
			if e = RestoreLightboatIDs(ctx, "sqlite", dsn, key, map[string][]string{"instance": {"29"}}, true); e == nil {
				t.Fatal("wrong snapshot accepted")
			}
			for _, apply := range []bool{false, true} {
				if e = RestoreLightboatIDs(ctx, "sqlite", dsn, key, legacyqz.ExternalIDs(tables), apply); e != nil {
					t.Fatal(e)
				}
			}
			repo, e = Open("sqlite", dsn, key)
			if e != nil {
				t.Fatal(e)
			}
		}
		rows, e := repo.LightboatIDs(ctx)
		if e != nil || rows["lines"]["92"] == "" || rows["instance"]["10"] == "" {
			t.Fatalf("billing IDs %v err %v", rows, e)
		}
		svc, e := lightboat.New(ctx, master.New(repo, nil), repo, nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		i, e := svc.Instance(ctx, url.Values{"host_id": {"10"}})
		if e != nil || i.Name != "guest" {
			t.Fatalf("legacy instance %q: %v", i.Name, e)
		}
		// Simulate a newly created VM whose internal ID is a deleted billing ID.
		if e = repo.db.Create(&instanceRow{ID: "30", Name: "replacement", NodeID: i.NodeID, State: "running"}).Error; e != nil {
			t.Fatal(e)
		}
		if _, e = svc.Instance(ctx, url.Values{"host_id": {"30"}}); e == nil {
			t.Fatal("archived ID resolved")
		}
		current, e := svc.Execute(ctx, "hostlist", url.Values{"search_tag": {"replacement"}})
		if e != nil {
			t.Fatal(e)
		}
		public := fmt.Sprint(current.([]map[string]any)[0]["id"])
		replacement, e := svc.Instance(ctx, url.Values{"host_id": {public}})
		if e != nil || public == "30" || replacement.Name != "replacement" {
			t.Fatalf("reused a deleted number or failed lookup: %q: %v", public, e)
		}
		data, e := svc.Execute(ctx, "hostlist", url.Values{"search_tag": {"guest"}})
		if e != nil || data.([]map[string]any)[0]["id"] != int64(10) {
			t.Fatalf("wrong external number: %v %v", data, e)
		}
		repo.Close()
	}
}
