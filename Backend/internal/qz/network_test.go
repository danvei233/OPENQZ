package qz

import (
	"net/http"
	"openqz/internal/master"
	"reflect"
	"testing"
)

func TestResetNetworkProtocol(t *testing.T) {
	for _, tc := range []struct{ kind, path string }{
		{"kvm", "/api/v1/vhost/resetIPVirtual"},
		{"hyperv", "/api/qzcloud/ResetNetwork"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			node, instance := nodeFixture(tc.kind)
			result := executeOn(t, node, instance, master.Operation{Action: "reset_network"}, func(r *http.Request) {
				assertRequest(t, r, tc.path)
				var body struct {
					Name    string           `json:"vm_name"`
					Network []map[string]any `json:"network"`
				}
				readJSON(t, r, &body)
				if body.Name != instance.Name || len(body.Network) != 2 || body.Network[0]["ip"] != "192.0.2.5" || body.Network[1]["ip"] != "198.51.100.7" {
					t.Errorf("unexpected reset payload: %+v", body)
				}
			}, `{"code":200}`)
			if result.Pending || result.State != instance.State {
				t.Fatalf("unexpected result: %+v", result)
			}
		})
	}
}

func TestSetInstanceIPsProtocol(t *testing.T) {
	for _, tc := range []struct{ kind, path string }{
		{"kvm", "/api/v1/vhost/updateIpsetVirtual"},
		{"hyperv", "/api/qzcloud/UpdateOrAddIpHyperVBat"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			node, instance := nodeFixture(tc.kind)
			executeOn(t, node, instance, master.Operation{Action: "set_ips"}, func(r *http.Request) {
				assertRequest(t, r, tc.path)
				var body map[string]any
				readJSON(t, r, &body)
				if tc.kind == "kvm" {
					if body["host_name"] != instance.Name || body["ip"] != "192.0.2.5,192.0.2.6" {
						t.Errorf("unexpected body: %#v", body)
					}
				} else {
					if body["vm_name"] != instance.Name || !reflect.DeepEqual(body["ip"], []any{"192.0.2.5", "192.0.2.6"}) {
						t.Errorf("unexpected body: %#v", body)
					}
				}
			}, `{"code":200}`)
		})
	}
}
