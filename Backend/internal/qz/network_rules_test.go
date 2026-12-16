package qz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"openqz/internal/master"
	"reflect"
	"strings"
	"testing"
)

func TestNetworkRuleProtocol(t *testing.T) {
	cases := []struct {
		kind, typ, path string
		add             bool
		body            map[string]any
	}{
		{"firewall", "kvm", "/api/v1/vhost/addNWVirtual", true, map[string]any{"host_name": "vm", "name": "rule", "action": "accept", "type": "in", "source": "ANY", "dport": "22", "enable": float64(1), "proto": "TCP"}},
		{"firewall", "kvm", "/api/v1/vhost/removeNWVirtual", false, map[string]any{"host_name": "vm", "name": "rule"}},
		{"firewall", "hyperv", "/api/qzcloud/AddAclExtendedHyperV", true, map[string]any{"vm_name": "vm", "name": "rule", "action": "1", "direction": "1", "remoteIPAddress": "ANY", "localPort": "22", "protocol": "TCP", "weight": "10"}},
		{"firewall", "hyperv", "/api/qzcloud/RemoveAclExtendedHyperV", false, map[string]any{"vm_name": "vm", "name": "rule"}},
		{"port", "kvm", "/api/v1/vhost/addPort", true, map[string]any{"sport": "12000", "dip": "10.0.0.2", "dport": "22"}},
		{"port", "kvm", "/api/v1/vhost/delPort", false, map[string]any{"sport": "12000", "dip": "10.0.0.2"}},
		{"port", "hyperv", "/api/qzcloud/addPort", true, map[string]any{"sport": "12000", "dip": "10.0.0.2", "dport": "22", "vm_name": "vm"}},
		{"port", "hyperv", "/api/qzcloud/delPort", false, map[string]any{"sport": "12000", "dip": "10.0.0.2", "dport": "22", "vm_name": "vm"}},
		{"domain", "hyperv", "/api/Forward/AddDomain", true, map[string]any{"vm_name": "vm", "domain": "example.test", "dip": "10.0.0.2"}},
		{"domain", "hyperv", "/api/Forward/DelDomain", false, map[string]any{"vm_name": "vm", "domain": "example.test", "dip": "10.0.0.2"}},
		{"domain", "kvm", "/api/v1/vhost/addDomain", true, map[string]any{"domain": "example.test", "dip": "10.0.0.2"}},
		{"domain", "kvm", "/api/v1/vhost/delDomain", false, map[string]any{"domain": "example.test", "dip": "10.0.0.2"}},
	}
	for _, tc := range cases {
		t.Run(tc.typ+tc.path, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assertRequest(t, r, tc.path)
				var body map[string]any
				readJSON(t, r, &body)
				if !reflect.DeepEqual(body, tc.body) {
					t.Errorf("body = %#v, want %#v", body, tc.body)
				}
				w.Write([]byte(`{"code":200}`))
			}))
			defer server.Close()
			node := master.Node{Type: tc.typ, URL: server.URL, APIKey: "fixture-key", Options: map[string]any{"forward_url": server.URL}}
			if tc.kind == "domain" {
				if tc.typ == "kvm" {
					node.Options["forward_url"] = "http://127.0.0.1:1"
				} else {
					node.URL = "http://127.0.0.1:1"
				}
			}
			rule := master.NetworkRule{Kind: tc.kind, Name: "rule", Direction: "in", Method: "accept", IP: "ANY", Port: "22", Protocol: "TCP", Priority: "10", SourcePort: "12000", DestinationPort: "22", DestinationIP: "10.0.0.2", Domain: "example.test"}
			if err := New("").ApplyNetworkRule(context.Background(), node, master.Instance{Name: "vm"}, rule, tc.add); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestHyperVDomainRequiresForwardingAddress(t *testing.T) {
	err := New("").ApplyNetworkRule(context.Background(), master.Node{Type: "hyperv", APIKey: "key"}, master.Instance{}, master.NetworkRule{Kind: "domain"}, true)
	if !errors.Is(err, master.ErrInvalid) {
		t.Fatalf("expected a forwarding configuration error, got %v", err)
	}
}

func TestNetworkRuleFailureHasSafeDiagnosticAndRetainsUncertainty(t *testing.T) {
	for _, tc := range []struct {
		status               int
		response, diagnostic string
		rejected             bool
	}{
		{http.StatusBadGateway, "node error carrying fixture-key and private data", "节点 HTTP 502：node error carrying [redacted] and private data", false},
		{http.StatusOK, `{"code":500,"msg":"fixture-key and private response"}`, "节点应答码 500：[redacted] and private response", true},
		{http.StatusOK, `{"msg":"fixture-key and private response"}`, "节点应答缺少有效状态码：[redacted] and private response", false},
		{http.StatusOK, "<html>fixture-key and private response</html>", "节点应答格式异常：<html>[redacted] and private response</html>", false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.response))
		}))
		node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "fixture-key"}
		rule := master.NetworkRule{Kind: "port", SourcePort: "12345", DestinationPort: "80", DestinationIP: "192.0.2.55"}
		err := New("").ApplyNetworkRule(context.Background(), node, master.Instance{Name: "vm"}, rule, true)
		server.Close()
		var reply nodeError
		if !errors.As(err, &reply) || reply.Rejected() != tc.rejected {
			t.Fatalf("wrong rejection certainty: %v", err)
		}
		if strings.Contains(err.Error(), "fixture-key") || reply.NodeDiagnostic() != tc.diagnostic {
			t.Fatalf("incorrect diagnostic: %q; error: %v", reply.NodeDiagnostic(), err)
		}
	}
}
