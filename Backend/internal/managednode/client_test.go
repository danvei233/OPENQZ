package managednode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
	"openqz/internal/qz"
)

type recordingHub struct {
	queries   []hostwire.Operation
	submits   []hostwire.Operation
	queryBody json.RawMessage
	taskError string
}

func (h *recordingHub) Query(_ context.Context, _ int64, op hostwire.Operation) (hostwire.Outcome, error) {
	h.queries = append(h.queries, op)
	return hostwire.Outcome{State: "succeeded", Result: h.queryBody}, nil
}

func (h *recordingHub) Submit(_ context.Context, _ int64, _, _ string, op hostwire.Operation) (hostcontrol.Task, error) {
	h.submits = append(h.submits, op)
	if h.taskError != "" {
		return hostcontrol.Task{State: "failed", Error: h.taskError}, nil
	}
	return hostcontrol.Task{State: "succeeded", Result: json.RawMessage(`true`)}, nil
}

func (*recordingHub) Task(context.Context, int64, int64) (hostcontrol.Task, error) {
	panic("synchronous fixture task should not be polled")
}

func TestNATOnlyRetriesDefinitePortConflict(t *testing.T) {
	h := &recordingHub{}
	c := Client{Hub: h}
	for _, tc := range []struct {
		diagnostic     string
		retry, release bool
	}{
		{domain.ErrMappingConflict.Error(), true, true},
		{domain.ErrMappingUnconfirmed.Error() + "\ncontext deadline exceeded", false, false},
		{domain.ErrMappingExists.Error(), false, false},
		{domain.ErrMappingTarget.Error(), false, true},
	} {
		h.taskError = tc.diagnostic
		err := c.call(context.Background(), 1, 10, "nat.create", "test", map[string]any{}, nil)
		var n nodeError
		if !errors.As(err, &n) || n.Rejected() != tc.release || errors.Is(err, domain.ErrPortOccupied) != tc.retry {
			t.Fatalf("unexpected result for %q: %#v", tc.diagnostic, err)
		}
	}
}

func TestPowerAcceptsBooleanTaskResultAndRefreshesNativeState(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"state":"Running"}`)}
	client := &Client{Hub: hub}
	instance := master.Instance{ID: "1409", State: "stopped", ControllerHostID: 100, ControllerInstanceID: 1}
	result, err := client.Execute(context.Background(), master.Node{}, instance, master.Operation{Action: "start", TaskID: "2024"})
	if err != nil || result.State != "running" {
		t.Fatalf("power result %+v, %v", result, err)
	}
	if len(hub.submits) != 1 || hub.submits[0].InstanceID != 1 || hub.submits[0].Action != "power" || len(hub.queries) != 1 {
		t.Fatalf("unexpected dispatch %+v, %+v", hub.submits, hub.queries)
	}
}

type delayedDeleteHub struct {
	recordingHub
	cancel   context.CancelFunc
	accepted bool
}

func (h *delayedDeleteHub) Submit(_ context.Context, hostID int64, _, _ string, op hostwire.Operation) (hostcontrol.Task, error) {
	h.submits = append(h.submits, op)
	h.cancel()
	if !h.accepted {
		return hostcontrol.Task{}, context.DeadlineExceeded
	}
	return hostcontrol.Task{ID: 14, HostID: hostID, InstanceID: op.InstanceID, Action: op.Action, State: "running"}, nil
}

func TestDeleteAwaitsOnlyAcknowledgedTask(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		h := &delayedDeleteHub{cancel: cancel, accepted: accepted}
		i := master.Instance{ID: "1409", State: "stopped", ControllerHostID: 100, ControllerInstanceID: 1}
		r, err := (&Client{Hub: h}).Execute(ctx, master.Node{}, i, master.Operation{Action: "delete", TaskID: "receipt"})
		cancel()
		if len(h.submits) != 1 || r.Pending != accepted || (err == nil) != accepted {
			t.Fatalf("accepted=%v, result=%+v, err=%v, submits=%d", accepted, r, err, len(h.submits))
		}
	}
}

func TestPortLimitWithoutHardwareChangeWhileRunning(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"state":"Running","cpu":2,"memory":2147483648}`)}
	c := Client{Hub: hub}
	i := master.Instance{CPU: 2, MemoryMB: 2048, DiskGB: 50, State: "running"}
	limit := 8
	result, err := c.updateInstance(t.Context(), 1, 2, i, master.Operation{CPU: 2, MemoryMB: 2048, DiskGB: 50, PortLimit: &limit})
	if err != nil || len(hub.submits) > 0 || result.State != "running" {
		t.Fatalf("unnecessary hardware mutation: %+v %v %v", result, err, hub.submits)
	}
}

func TestDeleteUsesBoundInstanceAndReleasesOwnedResources(t *testing.T) {
	hub := &recordingHub{}
	client := &Client{Hub: hub}
	instance := master.Instance{ID: "1409", State: "stopped", ControllerHostID: 100, ControllerInstanceID: 1, ControllerVMID: "imported-guid", Network: map[string]any{"_qz_hyperv_origin": "imported-guid"}}
	_, err := client.Execute(context.Background(), master.Node{}, instance, master.Operation{Action: "delete", TaskID: "2024"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hub.submits) != 1 || hub.submits[0].InstanceID != 1 || hub.submits[0].Action != "instance.delete" {
		t.Fatalf("unexpected dispatch %+v", hub.submits)
	}
	var params struct {
		DeleteStorage bool   `json:"deleteStorage"`
		VMID          string `json:"vmId"`
		DeleteBackups bool   `json:"deleteBackups"`
		Force         bool   `json:"force"`
	}
	if err := json.Unmarshal(hub.submits[0].Params, &params); err != nil || !params.DeleteStorage || !params.DeleteBackups || !params.Force || params.VMID != instance.ControllerVMID {
		t.Fatalf("invalid delete parameters %+v, %v", params, err)
	}
}

func TestGuestPasswordUsesBoundGuestAndReturnsRawHostError(t *testing.T) {
	hub := &recordingHub{taskError: "Set-LocalUser: Access is denied (0x80070005)"}
	client := &Client{Hub: hub}
	instance := master.Instance{ID: "1409", OSType: "windows", ControllerHostID: 100, ControllerInstanceID: 1}
	_, err := client.PortalOperation(context.Background(), master.Node{}, instance, "password", map[string]any{"password": "Test-password-42", "_taskId": "2025"})
	if err == nil || err.Error() != hub.taskError {
		t.Fatalf("raw error lost: %v", err)
	}
	var params struct{ Username, Password string }
	if err := json.Unmarshal(hub.submits[0].Params, &params); err != nil || params.Username != "Administrator" || params.Password != "Test-password-42" {
		t.Fatalf("invalid guest payload %+v, %v", params, err)
	}
}

func TestISOListUsesCachedCatalogUnlessRefreshWasRequested(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"items":[{"id":1,"kind":"iso","name":"installer.iso","guestOs":"other","systemId":"iso-1","displayName":"Installer"},{"id":2,"kind":"iso","name":"unregistered.iso"}]}`)}
	client := &Client{Hub: hub}
	result, err := client.PortalOperation(context.Background(), master.Node{}, master.Instance{
		ControllerHostID: 100, ControllerInstanceID: 1,
	}, "iso-list", map[string]any{"refresh": true})
	if err != nil || result["supported"] != true || len(result["items"].([]string)) != 1 || result["items"].([]string)[0] != "installer.iso" {
		t.Fatalf("ISO catalog result %#v, %v", result, err)
	}
	if len(hub.queries) != 1 || hub.queries[0].Action != "media.list" {
		t.Fatalf("expected one media catalog read, got %+v", hub.queries)
	}
	var params map[string]bool
	if err := json.Unmarshal(hub.queries[0].Params, &params); err != nil || !params["refresh"] {
		t.Fatalf("ISO catalog did not request a fresh scan: %s (%v)", hub.queries[0].Params, err)
	}
}

func TestGuestStatusLegacyPathAndManagedEnvironment(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"state":"online","generation":4,"environment":{"os":"windows","transport":"hvsock"}}`)}
	client := &Client{Hub: hub}
	status, err := client.GuestStatus(context.Background(), master.Node{}, master.Instance{})
	if err != nil || status.ReasonCode != "legacy_controller" || len(hub.queries) != 0 {
		t.Fatalf("legacy status %+v, %v", status, err)
	}
	status, err = client.GuestStatus(context.Background(), master.Node{}, master.Instance{ControllerHostID: 100, ControllerInstanceID: 1})
	if err != nil || status.State != "online" || status.Generation != 4 || !strings.Contains(string(status.Environment), "hvsock") {
		t.Fatalf("managed status %+v, %v", status, err)
	}
}

func TestMonitorMapsProbeSamples(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"cpuMilliPercent":25000,"memoryUsedBytes":400,"memoryMaxBytes":1000,"disks":[{"readBytesSec":1048576,"writeBytesSec":1048576}],"interfaces":[{"rxBytesSec":1024,"txBytesSec":2048}]}`)}
	client := &Client{Hub: hub}
	instance := master.Instance{ControllerHostID: 100, ControllerInstanceID: 1}
	result, err := client.PortalOperation(context.Background(), master.Node{}, instance, "monitor", nil)
	if err != nil {
		t.Fatal(err)
	}
	net := result["NetworkStats"].(map[string]any)
	if hub.queries[0].Action != "probe" || result["cpu"] != float64(25) || result["memory"] != float64(40) || result["diskIoMBps"] != float64(2) || net["BytesSentPersec"] != float64(2048) {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestUpdateExpandsBoundDataDisk(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"state":"Off","disks":[{"id":18,"role":"data","size":21474836480}]}`)}
	client := &Client{Hub: hub}
	instance := master.Instance{ID: "1409", DiskGB: 20, ControllerHostID: 100, ControllerInstanceID: 1}
	_, err := client.Execute(context.Background(), master.Node{}, instance, master.Operation{Action: "update", TaskID: "2024", CPU: 4, MemoryMB: 4096, DiskGB: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(hub.submits) != 2 || hub.submits[0].Action != "disk.edit" || hub.submits[1].Action != "update" {
		t.Fatalf("unexpected tasks: %+v", hub.submits)
	}
	var disk struct {
		VolumeID int64  `json:"volumeId"`
		Size     uint64 `json:"sizeBytes"`
	}
	if err := json.Unmarshal(hub.submits[0].Params, &disk); err != nil || disk.VolumeID != 18 || disk.Size != 30<<30 {
		t.Fatalf("disk request %+v, %v", disk, err)
	}
}

func TestUpdateRejectsAmbiguousDiskBeforeMutation(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"state":"Off","disks":[{"id":18,"role":"data","size":21474836480},{"id":19,"role":"data","size":21474836480}]}`)}
	client := &Client{Hub: hub}
	instance := master.Instance{ID: "1409", DiskGB: 20, ControllerHostID: 100, ControllerInstanceID: 1}
	_, err := client.Execute(context.Background(), master.Node{}, instance, master.Operation{Action: "update", TaskID: "2024", CPU: 4, MemoryMB: 4096, DiskGB: 30})
	if err == nil || len(hub.submits) != 0 {
		t.Fatalf("expected failure before mutation: %v %+v", err, hub.submits)
	}
}

func TestImportedHyperVGuestSelection(t *testing.T) {
	const guid = "12345678-1234-1234-1234-123456789abc"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/qzcloud/GetVmGuidHyperV" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"guid":"` + guid + `"}}`))
	}))
	defer server.Close()
	hub := &recordingHub{}
	c := &Client{Client: qz.New(""), Hub: hub}
	node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "key"}
	i := master.Instance{ControllerHostID: 1, ControllerInstanceID: 3, ControllerVMID: guid, Network: map[string]any{"_qz_hyperv_origin": guid}}
	for _, state := range []string{"online", "offline", "trust_failed", "not_configured"} {
		hub.queryBody = json.RawMessage(`{"reasonCode":"awaiting_enrollment","state":"` + state + `"}`)
		legacy, err := c.awaitingGuest(context.Background(), node, i)
		if err != nil || legacy != (state == "not_configured") {
			t.Fatal(state, legacy, err)
		}
	}
	i.ControllerVMID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	i.Network["_qz_hyperv_origin"] = i.ControllerVMID
	if legacy, err := c.awaitingGuest(context.Background(), node, i); legacy || err == nil {
		t.Fatal(legacy, err)
	}
}

func TestManagedHyperVVNCChecksNativeIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["vm_name"] != "native-name" {
			t.Errorf("unexpected request: %#v %v", body, err)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"guid":"12345678-1234-1234-1234-123456789abc","ver":3,"url":"viewer"}}`))
	}))
	defer server.Close()
	hub := &recordingHub{queryBody: json.RawMessage(`{"name":"native-name","guid":"12345678-1234-1234-1234-123456789abc"}`)}
	client := &Client{Client: qz.New(""), Hub: hub}
	instance := master.Instance{Name: "display-name", ControllerHostID: 100, ControllerInstanceID: 1}
	node := master.Node{Type: "hyperv", URL: server.URL, APIKey: "key"}
	result, err := client.PortalOperation(context.Background(), node, instance, "vnc", nil)
	if err != nil || !strings.Contains(result["url"].(string), "/viewer") {
		t.Fatalf("result %#v: %v", result, err)
	}
	hub.queryBody = json.RawMessage(`{"name":"native-name","guid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"}`)
	if _, err := client.PortalOperation(context.Background(), node, instance, "vnc", nil); err == nil || !strings.Contains(err.Error(), "GUID") {
		t.Fatalf("expected identity mismatch: %v", err)
	}
}

func TestManagedHyperVHistoryChecksIdentityAndReturnsSamples(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/qzcloud/GetVmGuidHyperV":
			_, _ = w.Write([]byte(`{"code":200,"data":{"guid":"12345678-1234-1234-1234-123456789abc"}}`))
		case "/api/qzcloud/GetCpuHistory":
			_, _ = w.Write([]byte(`{"code":200,"data":[{"optime":1700000000,"vm_value":"25"}]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	hub := &recordingHub{queryBody: json.RawMessage(`{"name":"native-name","guid":"12345678-1234-1234-1234-123456789abc"}`)}
	client := &Client{Client: qz.New(""), Hub: hub}
	result, err := client.PortalOperation(context.Background(), master.Node{Type: "hyperv", URL: server.URL, APIKey: "key"}, master.Instance{ControllerHostID: 100, ControllerInstanceID: 1}, "history-cpu", nil)
	if err != nil || result["supported"] != true || len(result["items"].([]any)) != 1 {
		t.Fatalf("history %#v: %v", result, err)
	}
}
func TestNetworkRejectsNATAndVPCRoleMismatch(t *testing.T) {
	hub := &recordingHub{queryBody: json.RawMessage(`{"nics":[{"id":11,"mac":"001122334455","role":"vpc"}]}`)}
	client := &Client{Hub: hub}
	instance := master.Instance{ControllerHostID: 100, ControllerInstanceID: 1, Network: map[string]any{
		"eth1": map[string]any{"ip": "192.168.9.42", "netmask": "255.255.255.0", "mac": "00:11:22:33:44:55"},
	}}
	_, err := client.Execute(context.Background(), master.Node{}, instance, master.Operation{Action: "reset_network", TaskID: "2026"})
	if err == nil || !strings.Contains(err.Error(), "角色") || len(hub.submits) != 0 {
		t.Fatalf("mismatched network was dispatched: %v %+v", err, hub.submits)
	}
}
