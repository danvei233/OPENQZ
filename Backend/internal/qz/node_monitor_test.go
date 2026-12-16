package qz

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"openqz/internal/master"
)

func TestNodeMonitoringEmptyAndFailure(t *testing.T) {
	reply := `{"code":200,"data":{"memory":0,"freeMemory":0,"space":[]}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, reply) }))
	defer server.Close()
	node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "secret"}
	client := New("")
	result, err := client.MonitorNode(context.Background(), node)
	if err != nil || result.MemUsage != nil || result.CPUUsage != nil || len(result.Space) != 0 || result.MemoryUnit != "GB" {
		t.Fatalf("zero memory result %#v, error %v", result, err)
	}
	node.Type = "kvm"
	result, err = client.MonitorNode(context.Background(), node)
	if err != nil || result.MemoryUnit != "MB" {
		t.Fatalf("KVM memory unit result %#v, error %v", result, err)
	}
	node.Type = "hyperv"
	reply = `{"code":200,"data":[]}`
	network, err := client.MonitorNodeNetwork(context.Background(), node)
	if err != nil || !network.Supported || len(network.Items) != 0 {
		t.Fatalf("empty network result %#v, error %v", network, err)
	}
	reply = `{"code":500,"msg":"node refused"}`
	if _, err := client.MonitorNode(context.Background(), node); err == nil {
		t.Fatal("node rejection should return error")
	}
	reply = `{"code":200,"data":{"vm":[1]}}`
	if _, err := client.MonitorNodeNetwork(context.Background(), node); err == nil {
		t.Fatal("malformed network entry should return error")
	}
}
