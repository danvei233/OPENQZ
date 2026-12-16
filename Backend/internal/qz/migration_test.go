package qz

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"openqz/internal/master"
)

func TestHyperVMigrationProtocol(t *testing.T) {
	events := []string{}
	handler := func(name, key string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("apikey") != key {
				t.Errorf("%s key mismatch", name)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if r.URL.Path == "/api/qzcloud/cancellationMigrate" {
				events = append(events, name+":cancel")
				if body["taskid"] != "task" || body["vm_name"] != "vm-42" {
					t.Errorf("cancel payload: %v", body)
				}
			} else {
				action := body["action"].(string)
				events = append(events, name+":"+action)
				data := body["data"].(map[string]any)
				if body["callback_param"] != "task" || data["vm_name"] != "vm-42" {
					t.Errorf("payload: %v", body)
				}
				if action == "migrate" && (data["migrate_node"] != "10.0.0.1:8000" || data["switch1"] != "external" || data["os_name"] != "noble.vhdx") {
					t.Errorf("target payload: %v", data)
				}
			}
			_, _ = w.Write([]byte(`{"code":200}`))
		}
	}
	sourceServer := httptest.NewServer(handler("source", "source-key"))
	defer sourceServer.Close()
	targetServer := httptest.NewServer(handler("target", "target-key"))
	defer targetServer.Close()
	source := master.Node{Type: "hyperv", URL: sourceServer.URL, APIKey: "source-key", Options: map[string]any{"migrate_node": "10.0.0.1:8000"}}
	target := master.Node{Type: "hyperv", URL: targetServer.URL, APIKey: "target-key", Options: map[string]any{"switch1": "external"}}
	instance := master.Instance{Name: "vm-42", OS: "noble", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}
	client := New("http://master.test")
	result, err := client.Migrate(context.Background(), source, target, instance, master.Operation{TaskID: "task"})
	if err != nil || !result.Pending {
		t.Fatalf("migration: %+v %v", result, err)
	}
	if err := client.CancelMigration(context.Background(), source, target, instance, "task"); err != nil {
		t.Fatal(err)
	}
	expected := []string{"source:export_zip", "target:migrate", "source:cancel", "target:cancel"}
	for i, value := range expected {
		if i >= len(events) || events[i] != value {
			t.Fatalf("events %v", events)
		}
	}
}

func TestMigrationPartialFailureStaysUncertainAndCancellationTriesBothNodes(t *testing.T) {
	sourceCalls, targetCalls := 0, 0
	sourceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceCalls++
		if r.URL.Path == "/api/qzcloud/cancellationMigrate" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":400}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer sourceServer.Close()
	targetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls++
		if r.URL.Path != "/api/qzcloud/cancellationMigrate" {
			_, _ = w.Write([]byte(`{"code":400,"msg":"no space"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer targetServer.Close()
	source := master.Node{Type: "hyperv", URL: sourceServer.URL, APIKey: "source"}
	target := master.Node{Type: "hyperv", URL: targetServer.URL, APIKey: "target"}
	client := New("http://master.test")
	_, err := client.Migrate(context.Background(), source, target, master.Instance{Name: "vm"}, master.Operation{TaskID: "task"})
	if err == nil {
		t.Fatal("expected partial failure")
	}
	var rejected interface{ Rejected() bool }
	if errors.As(err, &rejected) {
		t.Fatalf("partial migration was classified as definitive rejection: %v", err)
	}
	if err := client.CancelMigration(context.Background(), source, target, master.Instance{Name: "vm"}, "task"); err == nil {
		t.Fatal("expected source cancellation failure")
	}
	if sourceCalls != 2 || targetCalls != 2 {
		t.Fatalf("calls source=%d target=%d", sourceCalls, targetCalls)
	}
}
