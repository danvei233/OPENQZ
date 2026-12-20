package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/qz"
	"openqz/internal/store"
	"testing"
)

func TestNodeMonitoring(t *testing.T) {
	calls := 0
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.Header.Get("apikey") != "node-secret" {
			t.Errorf("unexpected request %s %q", r.Method, r.Header.Get("apikey"))
		}
		var body any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if b, ok := body.([]any); !ok || len(b) != 0 {
			t.Errorf("expected empty array, got %#v", body)
		}
		switch r.URL.Path {
		case "/api/v1/vhost/getCompanyInfo", "/api/qzcloud/GetCompanyInfo":
			fmt.Fprint(w, `{"code":200,"data":{"cpuUsage":"12.5","memory":"16","freeMemory":"4","ksm":"enabled","space":[{"name":"C:","size":"100","freeSpace":"40"}],"apiKey":"node-secret"}}`)
		case "/api/qzcloud/GetNetworkMonitoring":
			fmt.Fprint(w, `{"code":200,"data":{"vm-a":["4.5",2]}}`)
		default:
			t.Errorf("unexpected node path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer nodeServer.Close()
	db, err := store.Open("sqlite", t.TempDir()+"/monitor.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	service := master.New(db, qz.New(""))
	if err := service.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	kvm, err := service.AddNode(ctx, master.Node{Name: "kvm", Type: "kvm", URL: nodeServer.URL, APIKey: "node-secret"})
	if err != nil {
		t.Fatal(err)
	}
	hypervServer := httptest.NewServer(nodeServer.Config.Handler)
	defer hypervServer.Close()
	hyperv, err := service.AddNode(ctx, master.Node{Name: "hyperv", Type: "hyperv", URL: hypervServer.URL, APIKey: "node-secret"})
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(path, token string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/admin/nodes/"+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s status %d, want %d: %s", path, w.Code, status, w.Body.String())
		}
		var data map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	root, err := service.LoginAdmin(ctx, "root", "sample-root-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "root", master.Admin{Username: "limited", DisplayName: "Limited"}, "sample-limited-password", true); err != nil {
		t.Fatal(err)
	}
	limited, err := service.LoginAdmin(ctx, "limited", "sample-limited-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "root", master.Admin{Username: "viewer", DisplayName: "Viewer", Permissions: []string{"nodes.read"}}, "sample-viewer-password", true); err != nil {
		t.Fatal(err)
	}
	viewer, err := service.LoginAdmin(ctx, "viewer", "sample-viewer-password")
	if err != nil {
		t.Fatal(err)
	}
	request(kvm.ID+"/monitor", "", http.StatusUnauthorized)
	request(kvm.ID+"/monitor", limited, http.StatusForbidden)
	request("missing/monitor", root, http.StatusNotFound)
	if calls != 0 {
		t.Fatal("unauthorized or missing node reached node server")
	}
	for _, id := range []string{kvm.ID, hyperv.ID} {
		data := request(id+"/monitor", viewer, http.StatusOK)
		if data["cpuUsage"] != 12.5 || data["memUsage"] != 75.0 || data["memory"] != 16.0 || data["freeMemory"] != 4.0 {
			t.Fatalf("unexpected monitor: %#v", data)
		}
		if _, ok := data["apiKey"]; ok {
			t.Fatal("unexpected secret in monitoring response")
		}
		disks := data["space"].([]any)
		disk := disks[0].(map[string]any)
		if disk["name"] != "C:" || disk["size"] != 100.0 || disk["freeSpace"] != 40.0 {
			t.Fatalf("unexpected disk: %#v", disk)
		}
	}
	data := request(kvm.ID+"/network-monitor", root, http.StatusOK)
	if data["supported"] != false || len(data["items"].([]any)) != 0 {
		t.Fatalf("unexpected kvm network monitor %#v", data)
	}
	data = request(hyperv.ID+"/network-monitor", root, http.StatusOK)
	item := data["items"].([]any)[0].(map[string]any)
	if data["supported"] != true || item["instanceName"] != "vm-a" || item["outboundKBps"] != 4.5 || item["inboundKBps"] != 2.0 {
		t.Fatalf("unexpected hyperv network monitor %#v", data)
	}
	if calls != 3 {
		t.Fatalf("unexpected node request count: %d", calls)
	}
}
