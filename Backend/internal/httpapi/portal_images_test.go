package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type portalImageNode struct{ operations []master.Operation }

func (n *portalImageNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	n.operations = append(n.operations, op)
	return master.NodeResult{Pending: true}, nil
}

func TestPortalImagesFollowCurrentLineAndResourceLimits(t *testing.T) {
	for _, nodeType := range []string{"kvm", "hyperv"} {
		t.Run(nodeType, func(t *testing.T) {
			ctx := context.Background()
			db, err := store.Open("sqlite", t.TempDir()+"/images.db", make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			client := &portalImageNode{}
			service := master.New(db, client)
			save := func(kind string, fields map[string]any) map[string]any {
				t.Helper()
				resource, err := service.SaveResource(ctx, kind, "", fields, true)
				if err != nil {
					t.Fatal(err)
				}
				return resource
			}
			ids := []any{}
			addImage := func(name, fileName, osType string, cpu, memory, order int, disabled, linked bool) {
				t.Helper()
				fields := map[string]any{
					"name": name, "fileName": fileName, "osType": osType,
					"limitCpu": cpu, "limitMemory": memory, "sort": order, "disabled": disabled,
				}
				var image map[string]any
				if osType == "other" || strings.HasPrefix(fileName, "../") {
					// Existing data can contain entries that the current editor rejects.
					fields["id"] = name
					if err := db.SaveResource(ctx, "images", name, fields, true); err != nil {
						t.Fatal(err)
					}
					image = fields
				} else {
					image = save("images", fields)
				}
				if linked {
					ids = append(ids, image["id"])
				}
			}
			addImage("Ubuntu 24.04", "ubuntu-24.04", "ubuntu", 2, 2, 20, false, true)
			addImage("Debian 12", "debian-12", "debian", 1, 1, 10, false, true)
			addImage("Unlinked", "other-line", "ubuntu", 0, 0, 0, false, false)
			addImage("CPU limited", "cpu-image", "ubuntu", 4, 0, 0, false, true)
			addImage("Memory limited", "memory-image", "windows", 0, 4, 0, false, true)
			addImage("Disabled", "disabled-image", "ubuntu", 0, 0, 0, true, true)
			addImage("Unsupported", "other-os", "other", 0, 0, 0, false, true)
			addImage("Invalid file", "../bad-image", "ubuntu", 0, 0, 0, false, true)
			area := save("areas", map[string]any{"name": "area"})
			line := save("lines", map[string]any{"name": "line", "areaId": area["id"], "imageIds": ids})
			node, err := service.AddNode(ctx, master.Node{
				Name: "node", Type: nodeType, URL: "http://localhost", APIKey: "key",
				Options: map[string]any{"line_id": line["id"]},
			})
			if err != nil {
				t.Fatal(err)
			}
			create := func(name string) master.Task {
				t.Helper()
				task, err := service.Create(ctx, master.Instance{
					Name: name, NodeID: node.ID, OS: "old-os", OSType: "ubuntu", CPU: 2, MemoryMB: 2048, DiskGB: 20,
				}, "system-password", "panel-password")
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Callback(ctx, task.ID, "create", true); err != nil {
					t.Fatal(err)
				}
				return task
			}
			first, second := create("vm-one"), create("vm-two")
			token, err := service.LoginPortal(ctx, "instance", "vm-one", "panel-password")
			if err != nil {
				t.Fatal(err)
			}
			handler := httpapi.New(service, httpapi.Config{})
			request := func(method, id, suffix, body, bearer string, status int) []byte {
				t.Helper()
				r := httptest.NewRequest(method, "/api/v1/portal/instances/"+id+suffix, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				if bearer != "" {
					r.Header.Set("Authorization", "Bearer "+bearer)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s %s: %d, want %d, body %s", method, suffix, w.Code, status, w.Body.String())
				}
				return w.Body.Bytes()
			}
			request(http.MethodGet, first.InstanceID, "/images", "", "", http.StatusUnauthorized)
			request(http.MethodGet, second.InstanceID, "/images", "", token, http.StatusNotFound)
			var images []struct {
				ID           json.Number
				Name, Family string
			}
			if err := json.Unmarshal(request(http.MethodGet, first.InstanceID, "/images", "", token, http.StatusOK), &images); err != nil {
				t.Fatal(err)
			}
			names := []string{}
			for _, image := range images {
				names = append(names, image.Name)
				if image.Family == "" || image.ID == "" {
					t.Fatalf("missing image metadata: %#v", image)
				}
			}
			if !reflect.DeepEqual(names, []string{"Debian 12", "Ubuntu 24.04"}) {
				t.Fatalf("available images: %#v", images)
			}
			for _, image := range []string{"other-line", "cpu-image", "memory-image", "disabled-image"} {
				request(http.MethodPost, first.InstanceID, "/actions",
					fmt.Sprintf(`{"action":"reinstall","os":%q,"osType":"ubuntu","osPassword":"system-password"}`, image),
					token, http.StatusForbidden)
			}
			request(http.MethodPost, first.InstanceID, "/actions",
				`{"action":"reinstall","os":"ubuntu-24.04","osType":"windows","osPassword":"system-password"}`,
				token, http.StatusForbidden)
			if len(client.operations) != 2 {
				t.Fatalf("rejected image reached node: %#v", client.operations)
			}
			var task wireTask
			if err := json.Unmarshal(request(http.MethodPost, first.InstanceID, "/actions",
				`{"action":"reinstall","os":"debian-12","osType":"debian","osPassword":"system-password"}`,
				token, http.StatusAccepted), &task); err != nil {
				t.Fatal(err)
			}
			if err := service.Callback(ctx, task.ID.String(), "reinstall", true); err != nil {
				t.Fatal(err)
			}
			op := client.operations[len(client.operations)-1]
			if op.OS != "debian-12" || op.OSType != "debian" || op.Action != "reinstall" {
				t.Fatalf("incorrect reinstall parameters: %#v", op)
			}
			if _, err := service.SaveResource(ctx, "lines", line["id"].(string), map[string]any{"disabled": true}, false); err != nil {
				t.Fatal(err)
			}
			if string(request(http.MethodGet, first.InstanceID, "/images", "", token, http.StatusOK)) != "[]" {
				t.Fatal("disabled line still exposes images")
			}
			if _, err := service.Act(ctx, master.Principal{Kind: "admin"}, first.InstanceID, master.Operation{
				Action: "reinstall", OS: "manual-image", OSType: "ubuntu", Password: "system-password",
			}); err != nil {
				t.Fatalf("admin manual reinstall: %v", err)
			}
		})
	}
}
