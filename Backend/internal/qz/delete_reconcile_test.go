package qz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"openqz/internal/master"
)

func TestMissingVMProofRequiresExactHyperVStateResponse(t *testing.T) {
	for _, tc := range []struct {
		name        string
		nodeType    string
		action      string
		status      int
		body        string
		wantMissing bool
	}{
		{"explicit missing VM", "hyperv", "state", 501, `{"code":0,"data":"","msg":"Unable to find the Virtual Machine."}`, true},
		{"HTTP 404", "hyperv", "state", 404, `{"code":0,"msg":"Unable to find the Virtual Machine."}`, false},
		{"HTTP 500", "hyperv", "state", 500, `{"code":0,"msg":"Unable to find the Virtual Machine."}`, false},
		{"authentication failure", "hyperv", "state", 501, `{"code":401,"msg":"Unable to find the Virtual Machine."}`, false},
		{"different failure", "hyperv", "state", 501, `{"code":0,"msg":"Unable to find the network service."}`, false},
		{"unstructured body", "hyperv", "state", 501, `Unable to find the Virtual Machine.`, false},
		{"missing code", "hyperv", "state", 501, `{"msg":"Unable to find the Virtual Machine."}`, false},
		{"power command", "hyperv", "stop", 501, `{"code":0,"msg":"Unable to find the Virtual Machine."}`, false},
		{"different node", "kvm", "state", 501, `{"code":0,"msg":"Unable to find the Virtual Machine."}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("apikey") != "fixture-key" {
					t.Error("unauthenticated or non-read node request")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			node := master.Node{Type: tc.nodeType, URL: server.URL, APIKey: "fixture-key"}
			_, err := New("").Execute(context.Background(), node, master.Instance{Name: "fixture-vm"}, master.Operation{Action: tc.action})
			var evidence interface{ InstanceMissing() bool }
			missing := errors.As(err, &evidence) && evidence.InstanceMissing()
			if missing != tc.wantMissing {
				t.Fatalf("missing = %v, want %v; error = %v", missing, tc.wantMissing, err)
			}
		})
	}
}
