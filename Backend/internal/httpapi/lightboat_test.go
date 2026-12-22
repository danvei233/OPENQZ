package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/lightboat"
	"openqz/internal/master"
	"openqz/internal/store"
)

const billingKey = "test-only-lightboat-secret-value"

type billingNode struct{}

func (billingNode) Execute(_ context.Context, _ master.Node, i master.Instance, op master.Operation) (master.NodeResult, error) {
	state := i.State
	switch op.Action {
	case "create", "start", "restart", "unlock", "reinstall":
		state = "running"
	case "stop":
		state = "stopped"
	case "lock":
		state = "locked"
	}
	return master.NodeResult{State: state}, nil
}

func TestLightboatTaskInfo(t *testing.T) {
	h := billingFixture(t)
	call := func(method, path, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("apikey", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := call("GET", "/api/cloud/hostlist", billingKey)
	var hosts struct{ Data []struct{ ID json.Number } }
	if err := json.Unmarshal(w.Body.Bytes(), &hosts); err != nil || len(hosts.Data) != 1 {
		t.Fatal(w.Body.String())
	}
	id := hosts.Data[0].ID.String()
	w = call("POST", "/index.php/api/cloud/shutdown?host_id="+id+"&request_id=power1", billingKey)
	var task struct {
		Data struct {
			ID json.Number `json:"task_id"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil || task.Data.ID == "" {
		t.Fatal(w.Body.String())
	}
	for _, p := range []string{"/index.php/api/cloud/", "/api/cloud/"} {
		url := p + "task_info?task_id=" + task.Data.ID.String()
		if w := call("GET", url, "bad"); w.Code != 401 {
			t.Fatal(w.Code)
		}
		for _, method := range []string{"POST", "GET"} {
			w := call(method, url, billingKey)
			b := w.Body.String()
			if w.Code != 200 || !strings.Contains(b, `"state":"succeeded"`) || !strings.Contains(b, `"action":"shutdown"`) || strings.Contains(b, "sample-") || strings.Contains(b, "password") {
				t.Fatalf("unsafe or missing task: %s", b)
			}
		}
	}
}
func (billingNode) ApplyNetworkRule(context.Context, master.Node, master.Instance, master.NetworkRule, bool) error {
	return nil
}
func (billingNode) PortalOperation(context.Context, master.Node, master.Instance, string, map[string]any) (map[string]any, error) {
	return map[string]any{"cpu": 12.5, "NetworkStats": map[string]any{"BytesReceivedPersec": 55}}, nil
}
func billingFixture(t *testing.T) http.Handler {
	t.Helper()
	ctx := t.Context()
	db, e := store.Open("sqlite", t.TempDir()+"/test.db", make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	s := master.New(db, billingNode{})
	add := func(kind string, data map[string]any) string {
		t.Helper()
		v, e := s.SaveResource(ctx, kind, "", data, true)
		if e != nil {
			t.Fatal(kind, e)
		}
		return v["id"].(string)
	}
	area := add("areas", map[string]any{"name": "Region"})
	img := add("images", map[string]any{"name": "Ubuntu 24", "fileName": "noble", "osType": "ubuntu"})
	line := add("lines", map[string]any{"name": "Test line", "areaId": area, "imageIds": []any{img}, "snapshotNum": 3, "backupNum": 2, "reinstallNum": 3})
	add("products", map[string]any{"name": "Test product", "cpu": 2, "memoryGB": 4, "lineId": line, "price": 19.9})
	add("products", map[string]any{"name": "Local only", "cpu": 2, "memoryGB": 4, "price": 0})
	pool := add("ip-pools", map[string]any{"name": "pool"})
	add("private-ips", map[string]any{"poolId": pool, "ip": "172.26.0.2", "netmask": "255.255.0.0"})
	add("nat-ips", map[string]any{"ip": "192.168.9.2", "netmask": "255.255.255.0", "gateway": "192.168.9.1"})
	n, e := s.AddNode(ctx, master.Node{Name: "fixture", Type: "kvm", URL: "http://node.example:8000", APIKey: "fixture-key", Options: map[string]any{"line_id": line, "ip_pool_id": pool, "min_port": 30000, "max_port": 30100, "forward_url": "nat.example"}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Create(ctx, master.Instance{Name: "vm-10", NodeID: n.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 1024}, "sample-system", "sample-panel")
	if e != nil {
		t.Fatal(e)
	}
	adapter, e := lightboat.New(ctx, s, db, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	return httpapi.New(s, httpapi.Config{Lightboat: adapter, LightboatKey: billingKey})
}
func TestLightboatCatalog(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open("sqlite", t.TempDir()+"/catalog.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.EnsureProvisioningTemplate(ctx); err != nil {
		t.Fatal(err)
	}
	s := master.New(db, billingNode{})
	save := func(kind, id string, data map[string]any) string {
		t.Helper()
		saved, err := s.SaveResource(ctx, kind, id, data, id == "")
		if err != nil {
			t.Fatal(err)
		}
		return saved["id"].(string)
	}
	area := save("areas", "", map[string]any{"name": "旧名称"})
	line := save("lines", "", map[string]any{"name": "R620", "areaId": area, "areaName": "旧名称", "backupNum": 3})
	other := save("lines", "", map[string]any{"name": "GMK", "areaId": area})
	save("areas", area, map[string]any{"name": "山西"})
	save("products", "", map[string]any{"name": "未定价", "cpu": 1, "memoryGB": 1})
	save("products", "", map[string]any{"name": "零价", "cpu": 1, "memoryGB": 1, "price": 0})
	save("products", "", map[string]any{"name": "停用", "cpu": 1, "memoryGB": 1, "price": 5, "disabled": true})
	adapter, err := lightboat.New(ctx, s, db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(s, httpapi.Config{Lightboat: adapter, LightboatKey: billingKey})
	get := func(path string, target any) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("apikey", billingKey)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		var resp struct {
			Code int
			Data json.RawMessage
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Code != 1 || json.Unmarshal(resp.Data, target) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	var lines []map[string]any
	get("/api/cloud/line?line_id="+line, &lines)
	if len(lines) != 1 {
		t.Fatalf("line filter: %v", lines)
	}
	if lines[0]["area_name"] != "山西" || lines[0]["backup_num"] != float64(3) {
		t.Errorf("line: %v", lines)
	}
	products := func(query string) map[string]map[string]any {
		t.Helper()
		var rows map[string]map[string]any
		get("/api/cloud/product"+query, &rows)
		if rows == nil {
			t.Fatal("expected a product object, not null")
		}
		return rows
	}
	if local, err := s.Resources(ctx, "products"); err != nil || len(local) != 4 {
		t.Fatal("missing local templates", local, err)
	}
	// Existing catalogs predate price validation and may contain strings.
	for key, price := range map[string]any{"101": nil, "102": "00.00", "103": "invalid", "104": -1, "105": "0.001"} {
		data := map[string]any{"name": "legacy-" + key, "cpu": 1, "memoryGB": 1}
		if price != nil {
			data["price"] = price
		}
		if err := db.SaveResource(ctx, "products", key, data, true); err != nil {
			t.Fatal(err)
		}
	}
	if rows := products(""); len(rows) != 0 {
		t.Errorf("published local templates: %v", rows)
	}
	id := save("products", "", map[string]any{"name": "标准", "cpu": 2, "memoryGB": 4, "price": 19.9, "snapshotNum": 4, "lineId": line})
	shared := save("products", "", map[string]any{"name": "通用", "cpu": 1, "memoryGB": 2, "price": 0.01})
	if rows := products("?line_id=" + line); len(rows) != 2 || rows[id]["price"] != "19.90" || rows[id]["snapshot_num"] != float64(4) || rows[shared]["price"] != "0.01" {
		t.Errorf("priced products: %v", rows)
	}
	if rows := products("?line_id=" + other); len(rows) != 1 || rows[shared] == nil {
		t.Errorf("cross-line products: %v", rows)
	}
	save("products", id, map[string]any{"price": 0})
	if rows := products(""); len(rows) != 1 || rows[id] != nil {
		t.Errorf("zeroed product still published: %v", rows)
	}
	save("products", shared, map[string]any{"price": "99999999999999.99"})
	if rows := products(""); rows[shared]["price"] != "99999999999999.99" {
		t.Errorf("lost cents: %v", rows)
	}
	var areas []map[string]any
	get("/index.php/api/cloud/area", &areas)
	if len(areas) != 1 || areas[0]["area_name"] != "山西" || areas[0]["id"] != lines[0]["area_id"] {
		t.Errorf("areas: %v", areas)
	}
	save("areas", area, map[string]any{"disabled": true})
	get("/api/cloud/area", &areas)
	if len(areas) != 1 || areas[0]["state"] != float64(2) {
		t.Errorf("disabled area marked active: %v", areas)
	}
}

func TestLightboatAuthAndTicket(t *testing.T) {
	h := billingFixture(t)
	call := func(path, body, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("apikey", key)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	path := "/index.php/api/cloud/panel"
	form := "host_name=vm-10&panel_password=sample-panel"
	if w := call(path, form, "wrong"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call(path, form, billingKey)
	if w.Code != 302 {
		t.Fatal(w.Body.String())
	}
	u, e := url.Parse(w.Header().Get("Location"))
	if e != nil || !strings.HasPrefix(u.Fragment, "lightboat=") || strings.Contains(u.String(), "sample-panel") {
		t.Fatal("unsafe redirect")
	}
	ticket := `{"ticket":"` + strings.TrimPrefix(u.Fragment, "lightboat=") + `"}`
	for _, code := range []int{200, 401} {
		w = call("/api/v1/portal/lightboat", ticket, "")
		if w.Code != code {
			t.Fatalf("ticket status %d, want %d", w.Code, code)
		}
	}
	if w = call("/api/cloud/delete", "host_id=1&hostid=2", billingKey); !strings.Contains(w.Body.String(), "不一致") {
		t.Fatal(w.Body.String())
	}
}

// Go overlays compile the actual billing client without modifying the other checkout.
func TestLightboatOriginalClient(t *testing.T) {
	root := os.Getenv("XIAOHEI_BACKEND")
	if root == "" {
		t.Skip("set XIAOHEI_BACKEND to the xiaohei backend checkout")
	}
	handler := billingFixture(t)
	var calls sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Store(r.URL.Path, true)
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	testFile, e := filepath.Abs("testdata/lightboat_client_test.go")
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(root, "plugin-demo", "pluginv1", "automation_lightboat")
	virtual := filepath.Join(dir, "openqz_integration_test.go")
	raw, _ := json.Marshal(map[string]any{"Replace": map[string]string{virtual: testFile}})
	path := filepath.Join(t.TempDir(), "overlay.json")
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-overlay", path, "http_client.go", "main.go", "openqz_integration_test.go")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OPENQZ_TEST_ENDPOINT="+server.URL, "OPENQZ_TEST_KEY="+billingKey)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v: %s", e, out)
	}
	count := 0
	calls.Range(func(_, _ any) bool { count++; return true })
	if count != 34 {
		t.Fatalf("billing client exercised %d of 34 endpoints", count)
	}
}
