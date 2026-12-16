package qz

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"openqz/internal/master"
)

func TestPortalNodeOperations(t *testing.T) {
	cases := []struct {
		nodeType, action, path string
		input                  map[string]any
		expected               map[string]any
	}{
		{"kvm", "monitor", "/api/v1/vhost/realMonitorVirtual", nil, map[string]any{"host_name": "vm-one", "network_name": "vm-one"}},
		{"hyperv", "monitor", "/api/qzcloud/MonitorHyperV", nil, map[string]any{"vm_name": "vm-one"}},
		{"kvm", "thumbnail", "/api/v1/vhost/thumbnailHost", nil, map[string]any{"host_name": "vm-one", "width": float64(400), "height": float64(260)}},
		{"hyperv", "thumbnail", "/api/qzcloud/GetThumbnailImageHyperV", nil, map[string]any{"vm_name": "vm-one", "width": float64(400), "height": float64(260)}},
		{"hyperv", "history-cpu", "/api/qzcloud/GetCpuHistory", nil, map[string]any{"vm_name": "vm-one"}},
		{"hyperv", "history-memory", "/api/qzcloud/GetMemHistory", nil, map[string]any{"vm_name": "vm-one"}},
		{"hyperv", "history-network", "/api/qzcloud/GetNetworkHistory", nil, map[string]any{"vm_name": "vm-one"}},
		{"kvm", "password", "/api/v1/vhost/updatePawsswdVirtual", map[string]any{"password": "example-password"}, map[string]any{"host_name": "vm-one", "passwd": "example-password", "username": "root", "os_type": "ubuntu"}},
		{"hyperv", "password", "/api/qzcloud/SetPasswordHyperV", map[string]any{"password": "example-password"}, map[string]any{"vm_name": "vm-one", "password": "example-password"}},
		{"hyperv", "sync-time", "/api/qzcloud/SyncTimeHyperV", map[string]any{"enabled": true}, map[string]any{"vm_name": "vm-one", "state": float64(1)}},
		{"kvm", "vnc", "/api/v1/vhost/getVncPasswd", nil, map[string]any{"host_name": "vm-one"}},
		{"hyperv", "vnc", "/api/qzcloud/GetVmGuidHyperV", nil, map[string]any{"vm_name": "vm-one"}},
		{"kvm", "iso-list", "/api/v1/get_isolist_kvm", nil, map[string]any{"iso_path": "/iso"}},
		{"hyperv", "iso-list", "/api/qzcloud/GetISOList", nil, map[string]any{"iso_dir": "/iso"}},
		{"kvm", "iso-mount", "/api/v1/update_iso_kvm", map[string]any{"iso": "installer.iso"}, map[string]any{"host_name": "vm-one", "iso_path": "/iso/installer.iso"}},
		{"hyperv", "iso-mount", "/api/qzcloud/AttachISOHyperV", map[string]any{"iso": "installer.iso"}, map[string]any{"vm_name": "vm-one", "iso_path": "/iso\\installer.iso"}},
		{"kvm", "boot-order", "/api/v1/boot_order", map[string]any{"boot": "CD"}, map[string]any{"host_name": "vm-one", "boot": "iso"}},
		{"hyperv", "boot-order", "/api/qzcloud/SetVmBootOrderHyperV", map[string]any{"boot": "IDE"}, map[string]any{"vm_name": "vm-one", "first": "IDE"}},
	}
	for _, tc := range cases {
		t.Run(tc.nodeType+"/"+tc.action, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Header.Get("apikey") != "secret" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				var got map[string]any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, tc.expected) {
					t.Errorf("got %#v, want %#v", got, tc.expected)
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.action == "iso-list" {
					_, _ = w.Write([]byte(`{"code":200,"data":["installer.iso"]}`))
					return
				}
				if len(tc.action) > 8 && tc.action[:8] == "history-" {
					_, _ = w.Write([]byte(`{"code":200,"data":[{"optime":1700000000,"vm_value":"25"}]}`))
					return
				}
				_, _ = w.Write([]byte(`{"code":200,"data":{"cpu":25,"mem":50,"vncPasswd":"vnc-password","guid":"123456789-123","ver":3,"url":"viewer"}}`))
			}))
			defer server.Close()
			result, err := New("").PortalOperation(context.Background(), master.Node{Type: tc.nodeType, URL: server.URL, APIKey: "secret", Options: map[string]any{"iso_path": "/iso"}}, master.Instance{Name: "vm-one", OSType: "ubuntu"}, tc.action, tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if tc.action == "monitor" && result["cpu"] != float64(25) {
				t.Fatalf("unexpected data: %#v", result)
			}
			if len(tc.action) > 8 && tc.action[:8] == "history-" {
				if items, ok := result["items"].([]any); !ok || len(items) != 1 {
					t.Fatalf("unexpected history: %#v", result)
				}
			}
		})
	}
}

func TestPortalThumbnailResponseSize(t *testing.T) {
	picture := strings.Repeat("A", 128<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"pic": picture}})
	}))
	defer server.Close()
	result, err := New("").PortalOperation(context.Background(), master.Node{Type: "kvm", URL: server.URL, APIKey: "secret"}, master.Instance{Name: "vm-one"}, "thumbnail", nil)
	if err != nil || result["pic"] != picture {
		t.Fatalf("thumbnail response was truncated: %v", err)
	}
}

func TestPortalISOListAcceptsHyperVFilenameMapWithoutReturningPaths(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"data":{"rescue.iso":"F:\\ISO\\rescue.iso","Installer.ISO":"F:\\ISO\\Installer.ISO","notes.txt":"F:\\ISO\\notes.txt","..\\unsafe.iso":"F:\\unsafe.iso"}}`))
	}))
	defer server.Close()
	node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "secret", Options: map[string]any{"iso_path": `F:\ISO`}}
	result, err := New("").PortalOperation(context.Background(), node, master.Instance{}, "iso-list", nil)
	if err != nil || result["supported"] != true || !reflect.DeepEqual(result["items"], []string{"Installer.ISO", "rescue.iso"}) {
		t.Fatalf("ISO response: %#v, %v", result, err)
	}
}

func TestPortalISOListReportsMissingKVMRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(http.NotFound))
	defer server.Close()
	node := master.Node{Type: "kvm", URL: server.URL, APIKey: "secret", Options: map[string]any{"iso_path": "/iso"}}
	result, err := New("").PortalOperation(context.Background(), node, master.Instance{}, "iso-list", nil)
	if err != nil || result["supported"] != false || !reflect.DeepEqual(result["items"], []string{}) {
		t.Fatalf("missing ISO capability: %#v, %v", result, err)
	}
}

func TestPortalHistoryEmptyAndUnsupportedNode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"data":null}`))
	}))
	defer server.Close()
	node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "secret"}
	result, err := New("").PortalOperation(context.Background(), node, master.Instance{Name: "vm-one"}, "history-cpu", nil)
	if err != nil {
		t.Fatal(err)
	}
	if items, ok := result["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("unexpected empty history: %#v", result)
	}
	if result["supported"] != true {
		t.Fatalf("empty history for a supported API: %#v", result)
	}
	node.Type = "kvm"
	if result, err := New("").PortalOperation(context.Background(), node, master.Instance{Name: "vm-one"}, "history-cpu", nil); err != nil || result["supported"] != false {
		t.Fatalf("KVM history capability: %#v, %v", result, err)
	}
}

func TestPortalHistoryEndpointMissingIsAnUnsupportedCapability(t *testing.T) {
	for _, tc := range []struct {
		status      int
		response    string
		unsupported bool
	}{
		{http.StatusNotFound, "Not Found", true},
		{http.StatusNotFound, `{"code":404,"msg":"VM not found"}`, false},
		{http.StatusServiceUnavailable, "temporarily unavailable", false},
		{http.StatusOK, `{"code":404,"msg":"VM not found"}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/qzcloud/GetCpuHistory" {
				t.Errorf("unexpected history endpoint: %s", r.URL.Path)
			}
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.response))
		}))
		node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "secret"}
		result, err := New("").PortalOperation(context.Background(), node, master.Instance{Name: "vm-one"}, "history-cpu", nil)
		server.Close()
		if tc.unsupported {
			if err != nil || result["supported"] != false || len(result["items"].([]any)) != 0 {
				t.Fatalf("missing endpoint: %#v, %v", result, err)
			}
		} else if err == nil {
			t.Fatalf("node failure treated as a capability response: %#v", result)
		}
	}
}
