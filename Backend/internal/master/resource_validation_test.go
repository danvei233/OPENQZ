package master_test

import (
	"context"
	"errors"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

func TestCatalogValidationPreservesSavedValues(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/catalog.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, nodeStub{})
	product, err := service.SaveResource(ctx, "products", "", map[string]any{
		"name": "小型套餐", "cpu": 1, "memoryGB": 0.125, "cpuLimit": 100,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, update := range []map[string]any{
		{"cpu": 0}, {"cpu": 1.5}, {"memoryGB": 0}, {"cpuLimit": 101},
		{"snapshotNum": 1001}, {"portNum": -1}, {"memoryGB": "1"},
		{"price": -1}, {"price": 1.001}, {"price": "free"}, {"price": true}, {"price": nil},
	} {
		if _, err := service.SaveResource(ctx, "products", product["id"].(string), update, false); !errors.Is(err, master.ErrInvalid) {
			t.Fatalf("accepted invalid product update %#v: %v", update, err)
		}
	}
	saved, err := service.Resources(ctx, "products")
	if err != nil || len(saved) != 1 || saved[0]["cpu"] != float64(1) || saved[0]["memoryGB"] != 0.125 {
		t.Fatalf("invalid update changed saved product: %#v %v", saved, err)
	}
	for _, fields := range []map[string]any{
		{"name": "缺少规格"},
		{"name": "缺少文件", "osType": "ubuntu"},
		{"name": "路径", "fileName": "../ubuntu", "osType": "ubuntu"},
		{"name": "系统类型", "fileName": "ubuntu", "osType": "other"},
		{"name": "CPU 限制", "fileName": "ubuntu", "osType": "ubuntu", "limitCpu": -1},
	} {
		kind := "images"
		if fields["name"] == "缺少规格" {
			kind = "products"
		}
		if _, err := service.SaveResource(ctx, kind, "", fields, true); !errors.Is(err, master.ErrInvalid) {
			t.Fatalf("accepted invalid %s %#v: %v", kind, fields, err)
		}
	}
	if _, err := service.SaveResource(ctx, "images", "", map[string]any{
		"name": "Ubuntu", "fileName": "ubuntu22.04.vhdx", "osType": "ubuntu", "limitMemory": 0.125, "sort": -1,
	}, true); err != nil {
		t.Fatalf("valid fractional memory limit: %v", err)
	}
}

func TestCatalogRequiresLineAreaAndPublicIPv4Network(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/catalog.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, nodeStub{})

	t.Run("line area", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"name": "missing"},
			{"name": "blank", "areaId": " "},
			{"name": "wrong type", "areaId": 123},
		} {
			if _, err := service.SaveResource(ctx, "lines", "", fields, true); !errors.Is(err, master.ErrInvalid) {
				t.Errorf("accepted line without an area: %#v, %v", fields, err)
			}
		}
		area, err := service.SaveResource(ctx, "areas", "", map[string]any{"name": "地区"}, true)
		if err != nil {
			t.Fatal(err)
		}
		line, err := service.SaveResource(ctx, "lines", "", map[string]any{"name": "线路", "areaId": area["id"]}, true)
		if err != nil {
			t.Fatal(err)
		}
		id := line["id"].(string)
		if _, err := service.SaveResource(ctx, "lines", id, map[string]any{"areaId": ""}, false); !errors.Is(err, master.ErrInvalid) {
			t.Errorf("accepted clearing the line's area: %v", err)
		}
		line, err = service.SaveResource(ctx, "lines", id, map[string]any{"disabled": true}, false)
		if err != nil || line["disabled"] != true || line["areaId"] != area["id"] {
			t.Fatalf("partial update lost the line's area: %#v, %v", line, err)
		}
		if err := db.SaveResource(ctx, "lines", "legacy-line", map[string]any{"name": "旧线路"}, true); err != nil {
			t.Fatal(err)
		}
		line, err = service.SaveResource(ctx, "lines", "legacy-line", map[string]any{"disabled": true}, false)
		if err != nil || line["disabled"] != true {
			t.Fatalf("updating legacy line status: %#v, %v", line, err)
		}
	})

	t.Run("public IPv4 network", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"ip": "192.0.2.10"},
			{"ip": "192.0.2.11", "gateway": "192.0.2.1"},
			{"ip": "192.0.2.12", "netmask": "255.255.255.0"},
			{"ip": "192.0.2.13", "netmask": 24, "gateway": "192.0.2.1"},
			{"ip": "192.0.2.14", "netmask": "255.255.255.0", "gateway": " "},
		} {
			if _, err := service.SaveResource(ctx, "public-ips", "", fields, true); !errors.Is(err, master.ErrInvalid) {
				t.Errorf("accepted incomplete public IPv4: %#v, %v", fields, err)
			}
		}
		if _, err := service.BatchIPResources(ctx, "public-ips", map[string]any{
			"start": "192.0.2.20", "end": "192.0.2.21", "netmask": "255.255.255.0",
		}); !errors.Is(err, master.ErrInvalid) {
			t.Fatalf("accepted public IPv4 batch without a gateway: %v", err)
		}
		rows, err := service.BatchIPResources(ctx, "public-ips", map[string]any{
			"start": "192.0.2.20", "end": "192.0.2.21", "netmask": "255.255.255.0", "gateway": "192.0.2.1",
		})
		if err != nil || len(rows) != 2 {
			t.Fatalf("valid IPv4 batch: %#v, %v", rows, err)
		}
		id := rows[0]["id"].(string)
		if _, err := service.SaveResource(ctx, "public-ips", id, map[string]any{"gateway": nil}, false); !errors.Is(err, master.ErrInvalid) {
			t.Errorf("accepted clearing the public IPv4 gateway: %v", err)
		}
		row, err := service.SaveResource(ctx, "public-ips", id, map[string]any{"remark": "updated"}, false)
		if err != nil || row["netmask"] != "255.255.255.0" || row["gateway"] != "192.0.2.1" {
			t.Fatalf("partial update lost network settings: %#v, %v", row, err)
		}
		if err := db.SaveResource(ctx, "public-ips", "legacy-ip", map[string]any{"ip": "192.0.2.30"}, true); err != nil {
			t.Fatal(err)
		}
		row, err = service.SaveResource(ctx, "public-ips", "legacy-ip", map[string]any{"remark": "updated"}, false)
		if err != nil || row["remark"] != "updated" {
			t.Fatalf("updating legacy public IPv4 remark: %#v, %v", row, err)
		}
	})
}

func TestNATCatalogOnlySavesRouterSubnet(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/catalog.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, nodeStub{})
	nat, err := service.SaveResource(ctx, "nat-ips", "", map[string]any{"ip": "192.168.9.50"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"10.20.0.10", "172.26.0.100", "192.168.0.50"} {
		if _, err := service.SaveResource(ctx, "nat-ips", "", map[string]any{"ip": address}, true); !errors.Is(err, master.ErrInvalid) {
			t.Errorf("NAT create accepted %q: %v", address, err)
		}
		if _, err := service.SaveResource(ctx, "nat-ips", nat["id"].(string), map[string]any{"ip": address}, false); !errors.Is(err, master.ErrInvalid) {
			t.Errorf("NAT update accepted %q: %v", address, err)
		}
	}
	if _, err := service.BatchIPResources(ctx, "nat-ips", map[string]any{"start": "192.168.9.254", "end": "192.168.10.1"}); !errors.Is(err, master.ErrInvalid) {
		t.Fatalf("NAT batch accepted a range outside the subnet: %v", err)
	}
	if _, err := service.SaveResource(ctx, "private-ips", "", map[string]any{"ip": "172.26.0.100"}, true); err != nil {
		t.Fatalf("private IP inventory rejected the VPC address: %v", err)
	}
	rows, err := service.Resources(ctx, "nat-ips")
	if err != nil || len(rows) != 1 || rows[0]["ip"] != "192.168.9.50" {
		t.Fatalf("invalid requests changed NAT inventory: %#v, %v", rows, err)
	}
}
