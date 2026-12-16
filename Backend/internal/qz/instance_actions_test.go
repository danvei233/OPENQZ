package qz

import (
	"encoding/json"
	"net/http"
	"openqz/internal/master"
	"testing"
)

func TestAdministrativePowerAndRecreateProtocol(t *testing.T) {
	for _, tc := range []struct {
		nodeType, action, path string
		state                  int
	}{
		{"kvm", "poweroff", "/api/v1/vhost/powerOff", 0},
		{"kvm", "lock", "/api/v1/vhost/powerOff", 0},
		{"kvm", "unlock", "/api/v1/vhost/start", 0},
		{"hyperv", "poweroff", "/api/qzcloud/SetStateHyperV", 3},
		{"hyperv", "lock", "/api/qzcloud/SetStateHyperV", 3},
		{"hyperv", "unlock", "/api/qzcloud/SetStateHyperV", 2},
	} {
		t.Run(tc.nodeType+"/"+tc.action, func(t *testing.T) {
			node, instance := nodeFixture(tc.nodeType)
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, tc.path)
				var body map[string]any
				readJSON(t, r, &body)
				if tc.state != 0 && body["state"] != float64(tc.state) {
					t.Errorf("unexpected state: %v", body)
				}
			}, `{"code":200}`)
			if result.State != "" || !result.Pending {
				t.Errorf("unexpected result: %+v", result)
			}
		})
	}
	for _, nodeType := range []string{"kvm", "hyperv"} {
		t.Run(nodeType+"/recreate", func(t *testing.T) {
			node, instance := nodeFixture(nodeType)
			result := executeOn(t, node, instance, master.Operation{Action: "recreate", TaskID: "test", Password: "new-password"}, func(r *http.Request) {
				var body map[string]any
				readJSON(t, r, &body)
				if body["action"] != "create_vps" {
					t.Errorf("unexpected action: %v", body)
				}
				data := body["data"]
				if nodeType == "kvm" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(data.(string)), &parsed); err != nil {
						t.Fatal(err)
					}
					data = parsed
				}
				if data.(map[string]any)["re_create"] != float64(1) {
					t.Errorf("missing re_create: %v", data)
				}
			}, `{"code":200}`)
			if !result.Pending {
				t.Errorf("expected pending: %+v", result)
			}
		})
	}
}
