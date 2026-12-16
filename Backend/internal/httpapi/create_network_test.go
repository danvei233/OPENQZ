package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type allocationNode struct {
	dispatched chan master.Instance
}

func (n allocationNode) Execute(_ context.Context, _ master.Node, i master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.Action == "create" {
		n.dispatched <- i
		return master.NodeResult{Pending: true}, nil
	}
	return master.NodeResult{State: "stopped"}, nil
}

type allocationHTTP struct {
	db         *store.Store
	service    *master.Service
	nodeID     string
	pool       string
	token      string
	handler    http.Handler
	dispatched chan master.Instance
}

func allocationFixture(t *testing.T) allocationHTTP {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/allocation.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := allocationHTTP{db: db, dispatched: make(chan master.Instance, 8)}
	f.service = master.New(db, allocationNode{f.dispatched})
	if err := f.service.Bootstrap(ctx, "admin", "test-admin-password"); err != nil {
		t.Fatal(err)
	}
	f.pool = f.stock(t, "ip-pools", map[string]any{"name": "target"})
	node, err := f.service.AddNode(ctx, master.Node{Name: "target", Type: "kvm", URL: "http://127.0.0.1:1", APIKey: "local-fixture",
		Options: map[string]any{"ip_pool_id": f.pool, "dns1": "192.0.2.53", "dns2": "198.51.100.53"}})
	if err != nil {
		t.Fatal(err)
	}
	f.nodeID = node.ID
	f.handler = httpapi.New(f.service, httpapi.Config{})
	login := f.request("POST", "/login", map[string]any{"username": "admin", "password": "test-admin-password"})
	f.token = decodeAllocation[struct {
		Token string `json:"token"`
	}](t, login, http.StatusOK).Token
	return f
}

func (f allocationHTTP) stock(t *testing.T, kind string, data map[string]any) string {
	t.Helper()
	row, err := f.service.SaveResource(context.Background(), kind, "", data, true)
	if err != nil {
		t.Fatal(err)
	}
	return row["id"].(string)
}

func (f allocationHTTP) request(method, path string, payload any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(method, "/api/v1/admin"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.token)
	resp := httptest.NewRecorder()
	f.handler.ServeHTTP(resp, req)
	return resp
}

func decodeAllocation[T any](t *testing.T, response *httptest.ResponseRecorder, want int) T {
	t.Helper()
	var v T
	if response.Code != want {
		t.Fatalf("status=%d want=%d: %s", response.Code, want, response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (f allocationHTTP) provision(name string, allocation map[string]any) map[string]any {
	return map[string]any{
		"name": name, "remark": " allocated ", "nodeId": f.nodeID, "os": "noble", "osType": "ubuntu",
		"cpu": 1, "memoryMB": 512, "diskGB": 10, "osPassword": "local-system-password",
		"panelPassword": "local-panel-password", "networkAllocation": allocation,
	}
}

func (f allocationHTTP) candidates(t *testing.T) candidateResult {
	t.Helper()
	return decodeAllocation[candidateResult](t, f.request("GET", "/instances/network-candidates?nodeId="+f.nodeID, nil), http.StatusOK)
}

type candidateResult struct {
	Public                                          []map[string]any
	PublicAvailable, PrivateAvailable, NATAvailable int
}

func TestAutomaticNATUsesInventoryOrder(t *testing.T) {
	f := allocationFixture(t)
	f.stock(t, "private-ips", map[string]any{"ip": "172.26.0.90", "netmask": "255.255.255.0", "poolId": f.pool})
	f.stock(t, "private-ips", map[string]any{"ip": "172.26.0.11", "netmask": "255.255.255.0", "poolId": f.pool})
	stale := map[string]any{"ip": "10.20.0.2", "netmask": "255.255.255.0", "gateway": "10.20.0.1"}
	if err := f.db.SaveResource(context.Background(), "nat-ips", "stale-nat-address", stale, true); err != nil {
		t.Fatal(err)
	}
	if before := f.candidates(t); before.NATAvailable != 0 || before.PrivateAvailable != 2 {
		t.Fatalf("unexpected inventory for VPC and NAT: %+v", before)
	}
	decodeAllocation[map[string]any](t, f.request("POST", "/instances", f.provision("no-nat-stock", map[string]any{"mode": "nat"})), http.StatusConflict)
	assertNoAllocationDispatch(t, f)
	for _, flag := range []any{true, "true"} {
		manual := f.provision("invalid-manual-nat", nil)
		manual["network"] = map[string]any{"is_nat": flag, "eth1": stale}
		decodeAllocation[map[string]any](t, f.request("POST", "/instances", manual), http.StatusBadRequest)
	}
	for _, network := range []map[string]any{
		{"is_nat": true, "eth1": map[string]any{"ip": "192.168.9.52", "attachip": []any{stale}}},
		{"is_nat": true, "eth1": map[string]any{"ip": "192.168.9.52"}, "otherip": []string{"10.20.0.2"}},
	} {
		manual := f.provision("invalid-nat-attachment", nil)
		manual["network"] = network
		decodeAllocation[map[string]any](t, f.request("POST", "/instances", manual), http.StatusBadRequest)
	}
	assertNoAllocationDispatch(t, f)
	f.stock(t, "nat-ips", map[string]any{"ip": "192.168.9.51", "netmask": "255.255.255.0", "gateway": "192.168.9.1"})
	f.stock(t, "nat-ips", map[string]any{"ip": "192.168.9.14", "netmask": "255.255.255.0", "gateway": "192.168.9.1"})
	decodeAllocation[map[string]any](t, f.request("POST", "/instances", f.provision("inventory-order", map[string]any{"mode": "nat"})), http.StatusAccepted)
	i := <-f.dispatched
	if primary, management := i.Network["eth1"].(map[string]any)["ip"], i.Network["eth2"].(map[string]any)["ip"]; primary != "192.168.9.51" || management != "172.26.0.90" {
		t.Fatalf("first free inventory rows were not selected: %v / %v", primary, management)
	}
}

func TestCreateInstanceAllocatesPublicAndManagementIPs(t *testing.T) {
	f := allocationFixture(t)
	otherPool := f.stock(t, "ip-pools", map[string]any{"name": "other"})
	for _, pool := range []string{f.pool, otherPool} {
		address := "10.0.0.20"
		if pool == otherPool {
			address = "10.1.0.20"
		}
		f.stock(t, "private-ips", map[string]any{"ip": address, "poolId": pool, "netmask": "255.255.255.0", "mac": "02:00:00:00:00:20"})
	}
	foreignID := f.stock(t, "public-ips", map[string]any{"ip": "192.0.2.1", "poolId": otherPool, "netmask": "255.255.255.0", "gateway": "192.0.2.254"})
	attachedID := f.stock(t, "public-ips", map[string]any{"ip": "192.0.2.2", "poolId": f.pool, "netmask": "255.255.255.128", "gateway": "192.0.2.254"})
	mainID := f.stock(t, "public-ips", map[string]any{"ip": "192.0.2.3", "poolId": f.pool, "netmask": "255.255.255.0", "gateway": "192.0.2.254", "mac": "02:00:00:00:00:03", "bindIp": "203.0.113.3"})
	before := f.candidates(t)
	if before.PrivateAvailable != 1 || before.PublicAvailable != 2 || before.NATAvailable != 0 || len(before.Public) != 2 ||
		businessID(t, before.Public[0]["id"]) != attachedID || businessID(t, before.Public[1]["id"]) != mainID || before.Public[1]["publicIp"] != "203.0.113.3" || len(before.Public[1]) != 3 {
		t.Fatalf("candidates = %+v", before)
	}
	for _, selected := range []string{foreignID, mainID} {
		count := 2
		if selected == mainID {
			count = 3
		}
		decodeAllocation[map[string]any](t, f.request("POST", "/instances", f.provision("invalid", map[string]any{
			"mode": "public", "primaryResourceId": selected, "publicIPCount": count,
		})), http.StatusConflict)
	}
	mixed := f.provision("mixed", map[string]any{"mode": "public"})
	mixed["network"] = map[string]any{"eth1": map[string]any{"ip": "203.0.113.99"}}
	decodeAllocation[map[string]any](t, f.request("POST", "/instances", mixed), http.StatusBadRequest)
	request := f.provision("allocated", map[string]any{"mode": "public", "primaryResourceId": mainID, "publicIPCount": 2})
	request["configuration"] = map[string]any{"is_nat": false, "bandwidth": 20}
	task := decodeAllocation[wireTask](t, f.request("POST", "/instances", request), http.StatusAccepted)
	dispatched := <-f.dispatched
	main := dispatched.Network["eth1"].(map[string]any)
	management := dispatched.Network["eth2"].(map[string]any)
	if main["ip"] != "192.0.2.3" || main["public_ip"] != "203.0.113.3" || main["netmask"] != "255.255.255.0" ||
		main["gateway"] != "192.0.2.254" || main["mac"] != "02:00:00:00:00:03" || main["dns1"] != "192.0.2.53" || main["dns2"] != "198.51.100.53" ||
		management["ip"] != "10.0.0.20" || management["netmask"] != "255.255.255.0" || management["mac"] != "02:00:00:00:00:20" ||
		dispatched.Network["is_nat"] != false {
		t.Fatalf("dispatch network = %#v", dispatched.Network)
	}
	attachment, _ := json.Marshal(main["attachip"])
	if string(attachment) != `[{"ip":"192.0.2.2","mask":"255.255.255.128"}]` {
		t.Fatalf("attachments = %s", attachment)
	}
	if other, _ := json.Marshal(dispatched.Network["otherip"]); string(other) != `["192.0.2.2"]` {
		t.Fatalf("otherip = %s", other)
	}
	if persisted, err := f.db.Instance(context.Background(), task.InstanceID.String()); err != nil || persisted.Remark != "allocated" {
		t.Fatalf("saved instance remark = %q, err = %v", persisted.Remark, err)
	}
	during := f.candidates(t)
	if during.PrivateAvailable != 0 || during.PublicAvailable != 0 {
		t.Fatalf("reserved stock was advertised: %+v", during)
	}
	f.stock(t, "private-ips", map[string]any{"ip": "10.0.0.21", "poolId": f.pool, "netmask": "255.255.255.0"})
	decodeAllocation[map[string]any](t, f.request("POST", "/instances", f.provision("stale", map[string]any{
		"mode": "public", "primaryResourceId": mainID,
	})), http.StatusConflict)
	if err := f.service.Callback(context.Background(), task.ID.String(), "create", true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{mainID, attachedID} {
		row, err := f.db.Resource(context.Background(), "public-ips", id)
		if err != nil || row["instanceId"] != task.InstanceID.String() || row["used"] != true {
			t.Fatalf("assigned inventory = %#v, err = %v", row, err)
		}
	}
	assertNoAllocationDispatch(t, f)
}

func TestCreateInstanceChoosesDistinctAvailableIPs(t *testing.T) {
	f := allocationFixture(t)
	f.stock(t, "private-ips", map[string]any{"ip": "10.0.0.1", "poolId": f.pool, "netmask": "255.255.255.0"})
	f.stock(t, "public-ips", map[string]any{"ip": "10.0.0.1", "poolId": f.pool, "netmask": "255.255.255.0", "gateway": "10.0.0.254"})
	f.stock(t, "public-ips", map[string]any{"ip": "192.0.2.2", "poolId": f.pool, "netmask": "255.255.255.0", "gateway": "192.0.2.254"})
	decodeAllocation[wireTask](t, f.request("POST", "/instances", f.provision("distinct", map[string]any{"mode": "public"})), http.StatusAccepted)
	dispatched := <-f.dispatched
	if main := dispatched.Network["eth1"].(map[string]any); main["ip"] != "192.0.2.2" ||
		dispatched.Network["eth2"].(map[string]any)["ip"] != "10.0.0.1" {
		t.Fatalf("dispatch = %#v", dispatched.Network)
	}
}

func TestCreateInstanceAllocatesAndReleasesNATIPs(t *testing.T) {
	ctx := context.Background()
	f := allocationFixture(t)
	private := f.stock(t, "private-ips", map[string]any{"ip": "10.0.0.21", "poolId": f.pool, "netmask": "255.255.255.0"})
	nat := f.stock(t, "nat-ips", map[string]any{"ip": "192.168.9.2", "netmask": "255.255.255.0", "gateway": "192.168.9.1", "mac": "02:00:00:00:00:02"})
	before := f.candidates(t)
	if before.PrivateAvailable != 1 || before.NATAvailable != 1 || before.PublicAvailable != 0 {
		t.Fatalf("candidates = %+v", before)
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- f.request("POST", "/instances", f.provision(fmt.Sprintf("nat-%d", i), map[string]any{"mode": "nat"}))
		}()
	}
	wg.Wait()
	close(results)
	var task wireTask
	var conflicts int
	for response := range results {
		if response.Code == http.StatusConflict {
			conflicts++
			continue
		}
		task = decodeAllocation[wireTask](t, response, http.StatusAccepted)
	}
	if task.ID == "" || conflicts != 1 {
		t.Fatalf("task=%+v conflicts=%d", task, conflicts)
	}
	dispatched := <-f.dispatched
	if main := dispatched.Network["eth1"].(map[string]any); main["ip"] != "192.168.9.2" || main["gateway"] != "192.168.9.1" || dispatched.Network["is_nat"] != true {
		t.Fatalf("NAT dispatch = %#v", dispatched.Network)
	}
	assertNoAllocationDispatch(t, f)
	for kind, id := range map[string]string{"private-ips": private, "nat-ips": nat} {
		row, err := f.db.Resource(ctx, kind, id)
		if err != nil || row["pendingTask"] != task.ID.String() {
			t.Fatalf("reserved %s = %#v, err = %v", kind, row, err)
		}
	}
	if err := f.service.Callback(ctx, task.ID.String(), "create", false); err != nil {
		t.Fatal(err)
	}
	if after := f.candidates(t); after.PrivateAvailable != 1 || after.NATAvailable != 1 {
		t.Fatalf("released stock = %+v", after)
	}
	task = decodeAllocation[wireTask](t, f.request("POST", "/instances", f.provision("retry", map[string]any{"mode": "nat"})), http.StatusAccepted)
	if err := f.service.Callback(ctx, task.ID.String(), "create", true); err != nil {
		t.Fatal(err)
	}
	row, err := f.db.Resource(ctx, "nat-ips", nat)
	if err != nil || row["instanceId"] != task.InstanceID.String() || row["used"] != true {
		t.Fatalf("assigned NAT stock = %#v, err = %v", row, err)
	}
	decodeAllocation[wireTask](t, f.request("DELETE", "/instances/"+task.InstanceID.String(), nil), http.StatusAccepted)
	if after := f.candidates(t); after.PrivateAvailable != 1 || after.NATAvailable != 1 {
		t.Fatalf("stock after deletion = %+v", after)
	}
}

func assertNoAllocationDispatch(t *testing.T, f allocationHTTP) {
	t.Helper()
	select {
	case instance := <-f.dispatched:
		t.Fatalf("unexpected node dispatch for %s", instance.Name)
	default:
	}
}
