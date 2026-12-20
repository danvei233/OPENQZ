package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestAdminListsIncludeQZColumns(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/lists.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginAdmin(ctx, "root", "sample-root-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(s, httpapi.Config{})
	request := func(method, path, body string, status int, dst any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/"+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: status %d: %s", method, path, rec.Code, rec.Body)
		}
		if dst != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
	}
	var node map[string]any
	request(http.MethodPost, "nodes", `{"name":"A","type":"kvm","url":"http://localhost","apiKey":"secret"}`, 201, &node)
	request(http.MethodPost, "nodes", `{"name":"B","type":"hyperv","url":"http://localhost","apiKey":"secret"}`, 409, nil)
	request(http.MethodPost, "nodes", `{"name":"B","type":"hyperv","url":"http://localhost:8001","apiKey":"secret"}`, 201, nil)
	task, err := s.Create(ctx, master.Instance{Name: "vm", NodeID: businessID(t, node["id"]), OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "system-password", "instance-password")
	if err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "roles", `{"name":"Viewer","permissions":["nodes.read"]}`, 201, nil)
	var area map[string]any
	request(http.MethodPost, "resources/areas", `{"name":"华东","createdAt":"fake","updatedAt":"fake"}`, 201, &area)
	request(http.MethodPut, "resources/areas/"+businessID(t, area["id"]), `{"name":"华南","createdAt":"fake"}`, 200, nil)
	columns := func(path string, count int) []map[string]any {
		t.Helper()
		var rows []map[string]any
		request(http.MethodGet, path, "", 200, &rows)
		if len(rows) != count {
			t.Fatalf("%s: expected %d rows, got %+v", path, count, rows)
		}
		return rows
	}
	timestamp := func(row map[string]any, field string) time.Time {
		t.Helper()
		value, _ := row[field].(string)
		ts, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || ts.IsZero() {
			t.Fatalf("%s: expected timestamp, got %q", field, value)
		}
		return ts
	}
	nodes := columns("nodes", 2)
	if nodes[0]["instanceCount"] != float64(1) || nodes[1]["instanceCount"] != float64(0) || nodes[0]["apiKey"] != nil {
		t.Fatalf("list entries must include accurate counts without node credentials: %+v", nodes)
	}
	for _, path := range []string{"nodes", "admins", "roles", "resources/areas"} {
		count := 1
		if path == "nodes" {
			count = 2
		}
		row := columns(path, count)[0]
		created, updated := timestamp(row, "createdAt"), timestamp(row, "updatedAt")
		if updated.Before(created) || (path == "resources/areas" && !updated.After(created)) {
			t.Fatalf("%s: unexpected creation/update timestamps: %v / %v", path, created, updated)
		}
	}
	instance := columns("instances", 1)[0]
	if businessID(t, instance["id"]) != task.InstanceID || !timestamp(instance, "openedAt").Equal(task.CreatedAt) {
		t.Fatalf("instance should show its initial provisioning time: %+v", instance)
	}
}
