package qz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"openqz/internal/master"
)

func TestPowerRequestDistinguishesNotSentFromConnectionLostAfterDispatch(t *testing.T) {
	instance := master.Instance{Name: "fixture-vm"}
	cmd := master.Operation{Action: "start"}
	client := New("https://master.example.test")
	client.httpClient.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}
	node := master.Node{Type: "hyperv", URL: "http://qz-node.example.test", APIKey: "fixture-key"}
	_, err := client.Execute(context.Background(), node, instance, cmd)
	var outcome nodeError
	if !errors.As(err, &outcome) || !outcome.Rejected() || !strings.Contains(outcome.NodeDiagnostic(), "请求未下发") {
		t.Fatalf("connection refused before dispatch: %v, %+v", err, outcome)
	}

	var commands atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, "/api/qzcloud/SetStateHyperV")
		var payload map[string]any
		readJSON(t, r, &payload)
		commands.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)
	node.URL = server.URL
	_, err = New("").Execute(context.Background(), node, instance, cmd)
	if !errors.As(err, &outcome) || outcome.Rejected() || commands.Load() != 1 {
		t.Fatalf("disconnect after dispatch: %v, %+v; commands = %d", err, outcome, commands.Load())
	}
}

func TestKVMAsyncProtocol(t *testing.T) {
	create := `{
		"host_name":"vm-42","password":"test-password","template_path":"/tmpl","data_path":"/data","os_path":"/os",
		"cpu":2,"cpu_limit":80,"memory":1536,"os_type":"ubuntu","os_name":"noble","host_data":25,
		"os_iops":400,"os_read":20,"os_write":0,"switch_name1":"vmbr2","switch_name2":"private",
		"data_iops":700,"data_read":0,"data_write":30,"open_gpu":0,"mdevid":0,"vir_extensions":0,
		"ip":"192.0.2.5","attachip":[{"ip":"192.0.2.6","mask":"255.255.255.0"}],"gateway":"192.0.2.1",
		"netmask":"255.255.255.0","dns1":"192.0.2.53","dns2":"","mac":"02:00:00:00:00:01","bandwidth_in":100,
		"bandwidth_out":15,"ip1":"198.51.100.7","gateway1":"","netmask1":"255.255.255.0","mac1":"02:00:00:00:00:02",
		"otherip":[],"os_size":32,"is_vnc":0
	}`
	reinstall := `{
		"host_name":"vm-42","password":"test-password","template_path":"/tmpl","data_path":"/data","os_path":"/os",
		"os_type":"debian","os_name":"bookworm","ip":"192.0.2.5","attachip":[{"ip":"192.0.2.6","mask":"255.255.255.0"}],
		"gateway":"192.0.2.1","netmask":"255.255.255.0","dns1":"192.0.2.53","dns2":"","mac":"02:00:00:00:00:01",
		"ip1":"198.51.100.7","gateway1":"","netmask1":"255.255.255.0","mac1":"02:00:00:00:00:02","os_size":32
	}`
	for _, tc := range []struct {
		name, action, taskID, payload string
	}{
		{"create", "create_vps", "00742", create},
		{"reinstall", "reinstall", "ca2f00e0742", reinstall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, instance := nodeFixture("kvm")
			node.Options["switch2"] = "private"
			node.Options["os_iops_max"] = float64(400)
			node.Options["data_iops_max"] = float64(700)
			node.Options["os_read"] = float64(20)
			node.Options["data_write"] = float64(30)
			node.Options["cpu_limit"] = float64(80)
			node.Options["is_vnc"] = float64(0)
			instance.Network["is_nat"] = float64(1)
			result := executeOn(t, node, instance, master.Operation{
				Action: tc.name, TaskID: tc.taskID, OS: "bookworm", OSType: "debian", Password: "test-password",
			}, func(r *http.Request) {
				assertRequest(t, r, "/api/v1/vhost/createTask")
				var body struct {
					Data          string `json:"data"`
					Action        string `json:"action"`
					CallbackParam string `json:"callback_param"`
					State         int    `json:"state"`
					CallbackAPI   string `json:"callback_api"`
					CallbackApi   string
					CallbackUrl   string
				}
				readJSON(t, r, &body)
				if body.Action != tc.action || body.CallbackParam != tc.taskID || body.State != 1 || body.CallbackAPI != "https://master.example.test" || body.CallbackApi != body.CallbackAPI {
					t.Errorf("unexpected task envelope: %+v", body)
				}
				if body.CallbackUrl != "/api/callback/index" {
					t.Errorf("callback path = %q, want /api/callback/index", body.CallbackUrl)
				}
				assertJSON(t, body.Data, tc.payload)
			}, `{"code":200,"msg":"queued"}`)
			if !result.Pending || result.State != "" {
				t.Errorf("expected pending result, got %+v", result)
			}
		})
	}
}

func TestKVMDoesNotOverrideTemplateDiskWithDefaultSize(t *testing.T) {
	for _, action := range []string{"create", "reinstall"} {
		for _, size := range []float64{0, 20, 21} {
			node, instance := nodeFixture("kvm")
			node.Options["os_size"] = size
			task := kvmTask(instance, node.Options, master.Operation{Action: action})
			if actual, found := task["os_size"]; found != (size > 20) || found && actual != size {
				t.Errorf("%s with %v GB: unexpected os_size %v (present: %v)", action, size, actual, found)
			}
		}
	}
}

func TestKVMNATPayloadMatchesLiveDriverDefaults(t *testing.T) {
	node, instance := nodeFixture("kvm")
	node.Options["mdevid"] = "0"
	primary := object(instance.Network["eth1"])
	primary["attachip"] = []any{}
	instance.Network["is_nat"] = true

	for _, action := range []string{"create", "recreate", "reinstall"} {
		t.Run(action, func(t *testing.T) {
			executeOn(t, node, instance, master.Operation{Action: action}, func(r *http.Request) {
				assertRequest(t, r, "/api/v1/vhost/createTask")
				var body struct{ Data string }
				readJSON(t, r, &body)
				var payload map[string]any
				if err := json.Unmarshal([]byte(body.Data), &payload); err != nil {
					t.Fatal(err)
				}
				if got, exists := payload["attachip"]; exists {
					t.Errorf("unexpected empty attachip: %v", got)
				}
				if action != "reinstall" && payload["mdevid"] != float64(0) {
					t.Errorf("expected numeric 0 for disabled GPU, got %#v", payload["mdevid"])
				}
			}, `{"code":200}`)
		})
	}
}

func TestKVMCreateChoosesSwitchByNetworkMode(t *testing.T) {
	for _, tc := range []struct {
		name          string
		nat           bool
		routed, local string
		expected      string
	}{
		{"configured routed bridge", false, "vmbr-public", "vmbr-nat", "vmbr-public"},
		{"configured NAT bridge", true, "vmbr-public", "vmbr-nat", "vmbr-nat"},
		{"routed default", false, "", "vmbr-nat", "vmbr0"},
		{"NAT default", true, "vmbr-public", "", "vmbr2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, instance := nodeFixture("kvm")
			node.Options["switch1"] = tc.routed
			node.Options["switch3"] = tc.local
			instance.Network["is_nat"] = tc.nat
			executeOn(t, node, instance, master.Operation{Action: "create"}, func(r *http.Request) {
				var body struct{ Data string }
				readJSON(t, r, &body)
				var payload map[string]any
				if err := json.Unmarshal([]byte(body.Data), &payload); err != nil {
					t.Error(err)
					return
				}
				if got := payload["switch_name1"]; got != tc.expected {
					t.Errorf("switch_name1 = %v, want %q", got, tc.expected)
				}
			}, `{"code":200}`)
		})
	}
}

func TestHyperVAsyncProtocol(t *testing.T) {
	create := `{
		"vm_name":"vm-42","name":"vm-42","password":"test-password","template_path":"/tmpl","vhd_path":"/data",
		"vcpus":2,"cpu_limit":"100","os_type":"ubuntu","os_vhd_path":"/os","diff_disk":1,"max_memory_mb":1536,
		"min_memory_mb":512,"os_name":"noble.vhdx","os_min_iops":300,"os_max_iops":300,"max_iops":600,"min_iops":600,
		"data_size":25,"os_size":32,"vir_extensions":true,"node_name":"member1","mscluster_name":"cluster1",
		"network":[
			{"ip":"192.0.2.5","attachip":[{"ip":"192.0.2.6","mask":"255.255.255.0"}],"gateway":"192.0.2.1",
			"netmask":"255.255.255.0","dns1":"192.0.2.53","dns2":"","band_width":15,"mac":"02:00:00:00:00:01",
			"switch_name":"External","vlanid":108,"inlimit":25},
			{"ip":"198.51.100.7","gateway":"","netmask":"255.255.255.0","band_width":0,
			"mac":"02:00:00:00:00:02","switch_name":"Private","vlanid":201}
		],"otherip":"192.0.2.6,192.0.2.8"
	}`
	reinstall := `{
		"vm_name":"vm-42","name":"vm-42","password":"test-password","template_path":"/tmpl","vhd_path":"/data",
		"os_type":"debian","os_name":"bookworm.vhdx","os_size":32,
		"network":[
			{"ip":"192.0.2.5","attachip":[{"ip":"192.0.2.6","mask":"255.255.255.0"}],"gateway":"192.0.2.1",
			"netmask":"255.255.255.0","dns1":"192.0.2.53","dns2":"","band_width":15,"mac":"02:00:00:00:00:01",
			"switch_name":"External"},
			{"ip":"198.51.100.7","gateway":"","netmask":"255.255.255.0","band_width":0,
			"mac":"02:00:00:00:00:02","switch_name":"Private"}
		]
	}`
	for _, tc := range []struct {
		name, action, payload string
	}{
		{"create", "create_vps", create},
		{"reinstall", "reinstall", reinstall},
		{"reinstall-default-size", "reinstall", strings.Replace(reinstall, `,"os_size":32`, "", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, instance := nodeFixture("hyperv")
			node.Options["diff_disk"] = float64(1)
			node.Options["switch1"] = "External"
			node.Options["switch2"] = "Private"
			node.Options["node_name"] = "member1"
			node.Options["mscluster_name"] = "cluster1"
			node.Options["memory_dynamic"] = float64(1)
			node.Options["ram_start"] = float64(512)
			node.Options["metal"] = float64(2)
			node.Options["os_disk_maxiops"] = float64(300)
			node.Options["data_disk_maxiops"] = float64(600)
			node.Options["bandwidth_in"] = float64(25)
			node.Options["vlanid2"] = float64(201)
			instance.Network["vlanid1"] = float64(108)
			instance.Network["otherip"] = []any{"192.0.2.6", map[string]any{"ip": "192.0.2.8"}}
			if tc.name == "reinstall-default-size" {
				node.Options["os_size"] = 0
			}
			operation := tc.name
			if operation == "reinstall-default-size" {
				operation = "reinstall"
			}
			result := executeOn(t, node, instance, master.Operation{
				Action: operation, TaskID: "e134af", OS: "bookworm", OSType: "debian", Password: "test-password",
			}, func(r *http.Request) {
				assertRequest(t, r, "/api/qzcloud/CreateHyperVTask")
				var body map[string]json.RawMessage
				readJSON(t, r, &body)
				if len(body) != 5 || string(body["action"]) != fmt.Sprintf("%q", tc.action) ||
					string(body["callback_param"]) != `"e134af"` || string(body["state"]) != `"1"` ||
					string(body["callback_api"]) != `"https://master.example.test/api/callback/index"` {
					t.Errorf("unexpected task envelope: %v", body)
				}
				assertJSON(t, string(body["data"]), tc.payload)
			}, `{"code":"200","msg":"queued"}`)
			if !result.Pending || result.State != "" {
				t.Errorf("expected pending result, got %+v", result)
			}
		})
	}
}

func TestKVMSynchronousActions(t *testing.T) {
	for _, tc := range []struct {
		action, path, response, state string
	}{
		{"restart", "restart", `{"code":200}`, "running"},
		{"state", "getStateVirtual", `{"code":200,"data":{"status":"Running"}}`, "running"},
		{"state", "getStateVirtual", `{"code":200,"data":{"status":"stopped"}}`, "stopped"},
	} {
		t.Run(tc.action+"/"+tc.state, func(t *testing.T) {
			node, instance := nodeFixture("kvm")
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, "/api/v1/vhost/"+tc.path)
				var body json.RawMessage
				readJSON(t, r, &body)
				assertJSON(t, string(body), `{"host_name":"vm-42"}`)
			}, tc.response)
			if result.Pending || result.State != tc.state {
				t.Errorf("unexpected result: %+v", result)
			}
		})
	}
}

func TestKVMShutdownAcknowledgementDoesNotClaimVMStopped(t *testing.T) {
	node, instance := nodeFixture("kvm")
	result := executeOn(t, node, instance, master.Operation{Action: "stop", TaskID: "shutdown-task"}, func(r *http.Request) {
		assertRequest(t, r, "/api/v1/vhost/shutdown")
	}, `{"code":200}`)
	if !result.Pending || result.State == "stopped" {
		t.Fatalf("shutdown acknowledgement claimed completion: %+v", result)
	}
}

func TestPowerAcknowledgementWaitsForObservation(t *testing.T) {
	for _, tc := range []struct {
		kind, action, path, body string
	}{
		{"kvm", "start", "/api/v1/vhost/start", `{"host_name":"vm-42"}`},
		{"kvm", "stop", "/api/v1/vhost/shutdown", `{"host_name":"vm-42"}`},
		{"hyperv", "start", "/api/qzcloud/SetStateHyperV", `{"vm_name":"vm-42","state":2}`},
		{"hyperv", "stop", "/api/qzcloud/SetStateHyperV", `{"vm_name":"vm-42","state":4}`},
	} {
		t.Run(tc.kind+"/"+tc.action, func(t *testing.T) {
			node, instance := nodeFixture(tc.kind)
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, tc.path)
				var body json.RawMessage
				readJSON(t, r, &body)
				assertJSON(t, string(body), tc.body)
			}, `{"code":200}`)
			if !result.Pending || result.State != "" {
				t.Fatalf("power acknowledgement claimed completion: %+v", result)
			}
		})
	}
}

func TestKVMNetworkActions(t *testing.T) {
	for _, tc := range []struct{ action, path string }{
		{"disconnect", "closeNetwork"},
		{"connect", "openNetwork"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			node, instance := nodeFixture("kvm")
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, "/api/v1/vhost/"+tc.path)
				var body json.RawMessage
				readJSON(t, r, &body)
				assertJSON(t, string(body), `{"host_name":"vm-42"}`)
			}, `{"code":200,"msg":"success"}`)
			if result.Pending || result.State != "" {
				t.Errorf("unexpected network action result: %+v", result)
			}
		})
	}
}

func TestHyperVSynchronousActions(t *testing.T) {
	for _, tc := range []struct {
		action, path, body, response, state string
	}{
		{"state", "GetVmState", `{"vm_name":"vm-42"}`, `{"code":200,"data":{"state":"Stopped"}}`, "stopped"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			node, instance := nodeFixture("hyperv")
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, "/api/qzcloud/"+tc.path)
				var body json.RawMessage
				readJSON(t, r, &body)
				assertJSON(t, string(body), tc.body)
			}, tc.response)
			if result.Pending || result.State != tc.state {
				t.Errorf("unexpected result: %+v", result)
			}
		})
	}
}

func TestHyperVNetworkActions(t *testing.T) {
	for _, tc := range []struct {
		action string
		state  int
	}{
		{"disconnect", 2},
		{"connect", 1},
	} {
		t.Run(tc.action, func(t *testing.T) {
			node, instance := nodeFixture("hyperv")
			result := executeOn(t, node, instance, master.Operation{Action: tc.action}, func(r *http.Request) {
				assertRequest(t, r, "/api/qzcloud/SetVmNicsStateHyperV")
				var body json.RawMessage
				readJSON(t, r, &body)
				assertJSON(t, string(body), fmt.Sprintf(`{"state":%d,"vm_name":"vm-42","vlanid":""}`, tc.state))
			}, `{"code":200,"msg":"success"}`)
			if result.Pending {
				t.Errorf("network action unexpectedly became pending: %+v", result)
			}
		})
	}
}

func TestHyperVRestartQueriesStateBeforeChoosingCommand(t *testing.T) {
	for _, tc := range []struct {
		state, wantBody string
	}{
		{"Stopped", `{"vm_name":"vm-42","state":2}`},
		{"Running", `{"vm_name":"vm-42","state":11}`},
	} {
		t.Run(tc.state, func(t *testing.T) {
			calls := make(chan string, 4)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- r.URL.Path
				switch r.URL.Path {
				case "/api/qzcloud/GetVmState":
					assertRequest(t, r, "/api/qzcloud/GetVmState")
					var body json.RawMessage
					readJSON(t, r, &body)
					assertJSON(t, string(body), `{"vm_name":"vm-42"}`)
					fmt.Fprintf(w, `{"code":200,"data":{"state":%q}}`, tc.state)
				case "/api/qzcloud/SetStateHyperV":
					assertRequest(t, r, "/api/qzcloud/SetStateHyperV")
					var body json.RawMessage
					readJSON(t, r, &body)
					assertJSON(t, string(body), tc.wantBody)
					fmt.Fprint(w, `{"code":200}`)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer s.Close()
			node, instance := nodeFixture("hyperv")
			node.URL = s.URL
			got, err := New("").Execute(context.Background(), node, instance, master.Operation{Action: "restart"})
			if err != nil || got.Pending || got.State != "running" {
				t.Fatalf("Execute() = %+v, %v", got, err)
			}
			if len(calls) != 2 || <-calls != "/api/qzcloud/GetVmState" || <-calls != "/api/qzcloud/SetStateHyperV" {
				t.Error("expected state query followed by power command")
			}
		})
	}
}

func TestHyperVRestartDistinguishesReadFailureFromUnconfirmedDispatch(t *testing.T) {
	for _, failDuringUpdate := range []bool{false, true} {
		t.Run(fmt.Sprintf("dispatched=%t", failDuringUpdate), func(t *testing.T) {
			calls := make(chan string, 4)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- r.URL.Path
				if failDuringUpdate && r.URL.Path == "/api/qzcloud/GetVmState" {
					fmt.Fprint(w, `{"code":200,"data":{"state":"Running"}}`)
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer s.Close()
			node, instance := nodeFixture("hyperv")
			node.URL = s.URL
			_, err := New("").Execute(context.Background(), node, instance, master.Operation{Action: "restart"})
			var failure nodeError
			if !errors.As(err, &failure) || failure.Rejected() == failDuringUpdate {
				t.Fatalf("incorrect dispatch certainty: %v", err)
			}
			if len(calls) == 0 || <-calls != "/api/qzcloud/GetVmState" {
				t.Fatal("expected a state query first")
			}
			if failDuringUpdate && (len(calls) != 1 || <-calls != "/api/qzcloud/SetStateHyperV") {
				t.Fatal("expected exactly one restart request")
			}
			if !failDuringUpdate && len(calls) != 0 {
				t.Fatal("restart was sent without node state")
			}
		})
	}
}

func TestNodeFailureDoesNotReportSuccessfulState(t *testing.T) {
	for _, tc := range []struct {
		name, action, response, errorText string
		status                            int
	}{
		{"transport", "start", "unavailable", "503", 503},
		{"node error", "start", `{"code":"400","msg":"VM not found"}`, "VM not found", 200},
		{"HTML proxy", "start", `<html>proxy</html>`, "节点应答格式异常", 200},
		{"incomplete state", "state", `{"code":200,"data":{}}`, "status", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			}))
			defer s.Close()
			node, instance := nodeFixture("kvm")
			node.URL = s.URL
			result, err := New("").Execute(context.Background(), node, instance, master.Operation{Action: tc.action})
			if err == nil || !strings.Contains(err.Error(), tc.errorText) || result != (master.NodeResult{}) {
				t.Errorf("Execute() = %+v, %v, want empty result and error containing %q", result, err, tc.errorText)
			}
		})
	}
}

func TestNodeRedirectDoesNotForwardCredentials(t *testing.T) {
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("node redirect reached a second endpoint")
		fmt.Fprint(w, `{"code":200}`)
	}))
	defer receiver.Close()
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, receiver.URL, http.StatusTemporaryRedirect)
	}))
	defer nodeServer.Close()
	node, instance := nodeFixture("kvm")
	node.URL = nodeServer.URL
	_, err := New("").Execute(context.Background(), node, instance, master.Operation{Action: "start"})
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("expected HTTP 307 error, got %v", err)
	}
}

func TestNodeClientBypassesEnvironmentProxyForPrivateNodeRequests(t *testing.T) {
	// Use a named node URL so Go's built-in localhost exception cannot mask
	// accidental inheritance of HTTP_PROXY.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the environment proxy received a request destined for a QZ node")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, "/api/qzcloud/GetVmState")
		fmt.Fprint(w, `{"code":200,"data":{"state":"Running"}}`)
	}))
	defer nodeServer.Close()
	node, instance := nodeFixture("hyperv")
	node.URL = "http://qz-node.test"
	client := New("")
	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Fatal("the QZ client must use dedicated, direct node transport")
	}
	dialer := net.Dialer{}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "qz-node.test:80" {
			return nil, fmt.Errorf("unexpected network destination: %s", address)
		}
		return dialer.DialContext(ctx, network, nodeServer.Listener.Addr().String())
	}
	got, err := client.Execute(context.Background(), node, instance, master.Operation{Action: "state"})
	if err != nil || got.State != "running" {
		t.Fatalf("go client could not read the real node fixture: %+v, %v", got, err)
	}
}

func TestNodeFailureRedactsCredentialsFromResponse(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":400,"msg":"invalid settings for fixture-key and test-password"}`)
	}))
	defer s.Close()
	node, instance := nodeFixture("hyperv")
	node.URL = s.URL
	_, err := New("").Execute(context.Background(), node, instance, master.Operation{
		Action: "create", TaskID: "42", Password: "test-password",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid settings") || strings.Contains(err.Error(), "fixture-key") ||
		strings.Contains(err.Error(), "test-password") {
		t.Errorf("expected redacted node error, got %v", err)
	}
}

func TestWindowsVHDAddsExtensionOnlyWhenMissing(t *testing.T) {
	for _, tc := range []struct {
		image, want string
	}{
		{"noble", "noble.vhdx"},
		{"disk.vhdx", "disk.vhdx"},
		{"legacy.vhd", "legacy.vhd"},
		{"", ""},
	} {
		t.Run(tc.image, func(t *testing.T) {
			if got := windowsVHD(tc.image); got != tc.want {
				t.Errorf("windowsVHD(%q) = %q, want %q", tc.image, got, tc.want)
			}
		})
	}
}

func nodeFixture(kind string) (master.Node, master.Instance) {
	return master.Node{Type: kind, APIKey: "fixture-key", Options: map[string]any{
			"template_path": "/tmpl", "data_path": "/data", "os_path": "/os", "dns1": "192.0.2.53", "os_size": float64(32),
		}}, master.Instance{Name: "vm-42", OS: "noble", OSType: "ubuntu", CPU: 2, MemoryMB: 1536, DiskGB: 25,
			Network: map[string]any{
				"eth1": map[string]any{"ip": "192.0.2.5", "gateway": "192.0.2.1", "netmask": "255.255.255.0", "mac": "02:00:00:00:00:01",
					"attachip": []any{map[string]any{"ip": "192.0.2.6", "mask": "255.255.255.0"}}},
				"eth2":    map[string]any{"ip": "198.51.100.7", "gateway": "198.51.100.1", "netmask": "255.255.255.0", "mac": "02:00:00:00:00:02"},
				"otherip": []any{}, "bandwidth": float64(15),
			}}
}

func executeOn(t *testing.T, node master.Node, instance master.Instance, op master.Operation, check func(*http.Request), reply string) master.NodeResult {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check(r)
		fmt.Fprint(w, reply)
	}))
	defer s.Close()
	node.URL = s.URL
	got, err := New("https://master.example.test/").Execute(context.Background(), node, instance, op)
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}
	return got
}

func assertRequest(t *testing.T, r *http.Request, path string) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("apikey") != "fixture-key" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("unexpected request: %s %s, apikey %q, content type %q", r.Method, r.URL.Path, r.Header.Get("apikey"), r.Header.Get("Content-Type"))
	}
}

func readJSON(t *testing.T, r *http.Request, v any) {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		t.Errorf("decode %s request: %v", r.URL.Path, err)
	}
}

func assertJSON(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("bad fixture: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &a); err != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("JSON payload mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestManagementTaskProtocol(t *testing.T) {
	for _, nodeType := range []string{"kvm", "hyperv"} {
		for _, action := range []string{"update", "delete"} {
			t.Run(nodeType+"/"+action, func(t *testing.T) {
				node, instance := nodeFixture(nodeType)
				node.Options["backup_path"] = "/backup"
				op := master.Operation{Action: action, TaskID: "task-1", CPU: 4, MemoryMB: 4096, DiskGB: 80}
				result := executeOn(t, node, instance, op, func(r *http.Request) {
					var envelope map[string]any
					readJSON(t, r, &envelope)
					expectedAction := "update_vps"
					if action == "delete" {
						expectedAction = "remove_vps"
					}
					if envelope["action"] != expectedAction || envelope["callback_param"] != "task-1" {
						t.Fatalf("unexpected envelope: %#v", envelope)
					}
					var data map[string]any
					if nodeType == "kvm" {
						if err := json.Unmarshal([]byte(envelope["data"].(string)), &data); err != nil {
							t.Fatal(err)
						}
					} else {
						data = envelope["data"].(map[string]any)
					}
					hostField := "host_name"
					if nodeType == "hyperv" {
						hostField = "vm_name"
					}
					if data[hostField] != "vm-42" {
						t.Fatalf("incorrect host: %#v", data)
					}
					if action == "delete" {
						field := "backup_path"
						if nodeType == "hyperv" {
							field = "back_dir"
						}
						if data[field] != "/backup" {
							t.Fatalf("incorrect backup path: %#v", data)
						}
					} else {
						cpuField, memoryField, diskField := "cpu", "memory", "host_data"
						if nodeType == "hyperv" {
							cpuField, memoryField, diskField = "vcpus", "max_memory_mb", "data_size"
						}
						if data[cpuField] != float64(4) || data[memoryField] != float64(4096) || data[diskField] != float64(80) {
							t.Fatalf("incorrect configuration: %#v", data)
						}
					}
				}, `{"code":200}`)
				if !result.Pending {
					t.Fatal("expected pending task")
				}
			})
		}
	}
}

func TestHTTPFailureRetainsKnownRejection(t *testing.T) {
	for _, tc := range []struct {
		name, body          string
		status              int
		truncated, rejected bool
	}{
		{"missing route", "404 page not found", http.StatusNotFound, false, true},
		{"Hyper-V license error", `"软件授权异常："`, http.StatusUnauthorized, false, true},
		{"missing route with interrupted body", "404 page not found", http.StatusNotFound, true, true},
		{"legacy failure over HTTP 501", `{"code":0,"msg":"fixture-key test-password refused"}`, http.StatusNotImplemented, false, true},
		{"legacy string failure over HTTP 500", `{"code":"500","msg":"refused"}`, http.StatusInternalServerError, false, true},
		{"proxy failure", "upstream error", http.StatusBadGateway, false, false},
		{"conflicting success envelope", `{"code":200}`, http.StatusInternalServerError, false, false},
		{"interrupted failure envelope", `{"code":0}`, http.StatusNotImplemented, true, false},
		{"interrupted success envelope", `{"code":200}`, http.StatusOK, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.truncated {
					w.Header().Set("Content-Length", "1024")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			t.Cleanup(server.Close)
			node := master.Node{Type: "kvm", URL: server.URL, APIKey: "fixture-key"}
			result, err := New("").Execute(context.Background(), node, master.Instance{Name: "vm"}, master.Operation{Action: "create", Password: "test-password"})
			var outcome nodeError
			if !errors.As(err, &outcome) || outcome.Rejected() != tc.rejected || result.Pending {
				t.Fatalf("HTTP failure certainty: result=%+v error=%v rejected=%t, want %t", result, err, outcome.Rejected(), tc.rejected)
			}
			if tc.status != http.StatusOK && !strings.Contains(outcome.NodeDiagnostic(), fmt.Sprintf("HTTP %d", tc.status)) {
				t.Fatalf("HTTP status was lost: %q", outcome.NodeDiagnostic())
			}
			if strings.Contains(err.Error(), "fixture-key") || strings.Contains(err.Error(), "test-password") {
				t.Fatalf("node credentials leaked: %v", err)
			}
			if tc.status == http.StatusUnauthorized && !strings.Contains(outcome.NodeDiagnostic(), "软件授权异常：") {
				t.Fatalf("license error was lost: %q", outcome.NodeDiagnostic())
			}
			if strings.Contains(outcome.NodeDiagnostic(), "fixture-key") || strings.Contains(outcome.NodeDiagnostic(), "test-password") {
				t.Fatalf("node credentials leaked in task diagnostic: %q", outcome.NodeDiagnostic())
			}
		})
	}
}
