package qz

import (
	"encoding/json"
	"net/http"
	"openqz/internal/master"
	"testing"
)

func TestRecoveryPointTaskProtocol(t *testing.T) {
	for _, typ := range []string{"kvm", "hyperv"} {
		for _, action := range []string{"create_snapshot", "restore_snapshot", "remove_snapshot", "create_backup", "restore_backup", "remove_backup"} {
			t.Run(typ+"/"+action, func(t *testing.T) {
				node, instance := nodeFixture(typ)
				node.Options["backup_path"] = "/backups"
				result := executeOn(t, node, instance, master.Operation{Action: action, TaskID: "task", RecoveryPointName: "point-1"}, func(r *http.Request) {
					var envelope map[string]any
					readJSON(t, r, &envelope)
					if envelope["action"] != action || envelope["callback_param"] != "task" {
						t.Errorf("envelope: %v", envelope)
					}
					var data map[string]any
					if typ == "kvm" {
						assertRequest(t, r, "/api/v1/vhost/createTask")
						if err := json.Unmarshal([]byte(envelope["data"].(string)), &data); err != nil {
							t.Fatal(err)
						}
					} else {
						assertRequest(t, r, "/api/qzcloud/CreateHyperVTask")
						data = envelope["data"].(map[string]any)
					}
					if data["name"] != "point-1" {
						t.Errorf("data: %v", data)
					}
					key := "host_name"
					if typ == "hyperv" {
						key = "vm_name"
					}
					if data[key] != "vm-42" {
						t.Errorf("data: %v", data)
					}
					if action[len(action)-6:] == "backup" {
						key = "backup_path"
						if typ == "hyperv" {
							key = "back_dir"
						}
						if data[key] != "/backups" {
							t.Errorf("data: %v", data)
						}
					}
				}, `{"code":200}`)
				if !result.Pending {
					t.Errorf("result: %+v", result)
				}
			})
		}
	}
}
