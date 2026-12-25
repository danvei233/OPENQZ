package managednode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type provisionHub struct {
	operations  []hostwire.Operation
	keys        []string
	guestState  string
	noBootstrap bool
}

func (h *provisionHub) Query(_ context.Context, _ int64, op hostwire.Operation) (hostwire.Outcome, error) {
	var result string
	switch op.Action {
	case "media.list":
		result = `{"items":[{"id":4,"ref":"image-4","kind":"image","name":"ubuntu-guest.vhdx","guestOs":"linux","generation":1,"virtualSize":32212254720,"systemId":"ubuntu","displayName":"Ubuntu","osType":"ubuntu"}]}`
	case "capabilities":
		result = `{"guest-bootstrap.v1":{"identityInjection":true}}`
		if h.noBootstrap {
			result = `{}`
		}
	case "guest.status":
		result = `{"state":"` + h.guestState + `"}`
	case "get":
		result = `{"nics":[{"id":7,"mac":"001122334455"}]}`
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(result)}, nil
}

func TestReinstallRequiresGuestIdentityBeforeMutating(t *testing.T) {
	hub := &provisionHub{noBootstrap: true}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	_, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op)
	if err == nil || !strings.Contains(err.Error(), "Guest") || len(hub.operations) != 0 {
		t.Fatalf("unexpected identity preflight: %v, %+v", err, hub.operations)
	}
}

type rebuildHub struct{ provisionHub }

type pendingCreateHub struct {
	rebuildHub
	receipt  hostcontrol.Task
	progress string
}

func (h *pendingCreateHub) TaskByKey(_ context.Context, host int64, key string) (hostcontrol.Task, error) {
	if host != 1 || key != requestKey(1, 32929, "instance.create", "create-key") {
		return hostcontrol.Task{}, hostcontrol.ErrMissing
	}
	return h.receipt, nil
}

func (h *pendingCreateHub) Query(_ context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if host != 1 || op.Action != "task.get" || op.LookupTaskID != 752 {
		return hostwire.Outcome{}, errors.New("catalog changed while provisioning")
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(h.progress)}, nil
}

func TestCreateResumesReceiptWithoutCatalogOrResubmit(t *testing.T) {
	h := &pendingCreateHub{receipt: hostcontrol.Task{ID: 752, HostID: 1, InstanceID: 32929, Action: "instance.create", State: "running"},
		progress: `{"id":752,"instanceId":32929,"state":"running","progress":{"stage":"copy","done":536870912,"total":1073741824}}`}
	c := Client{Hub: h}
	vm := master.Instance{Name: "vm-test", ControllerHostID: 1, ControllerInstanceID: 32929}
	run := func() (master.NodeResult, error) {
		return c.ExecuteManagedProvision(t.Context(), master.Node{Type: "hyperv"}, vm, master.Operation{Action: "create", TaskID: "create-key", Password: "test"})
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "50%") || !strings.Contains(err.Error(), "752") {
		t.Fatalf("expected actual copy progress, got %v", err)
	}
	h.progress = `{"id":752,"instanceId":22,"state":"running","progress":{"stage":"copy","done":1,"total":2}}`
	if _, err := run(); err == nil || strings.Contains(err.Error(), "50%") {
		t.Fatalf("foreign progress: %v", err)
	}
	h.receipt.State = "succeeded"
	h.receipt.Result = json.RawMessage(`{"name":"vm-test","guid":"verified","state":"Running"}`)
	if result, err := run(); err != nil || result.State != "running" || len(h.operations) != 0 {
		t.Fatalf("receipt not consumed: %+v %v", result, err)
	}
	h.receipt.State = "failed"
	h.receipt.Error = "disk full"
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("lost failure: %v", err)
	}
}

func (h *rebuildHub) Query(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	switch op.Action {
	case "media.list":
		return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`{"items":[{"id":4,"kind":"image","name":"windows11-guest.vhdx","generation":1,"virtualSize":42949672960,"guestOs":"windows","systemId":"WIN11-ac1bf6","displayName":"Windows 11"}]}`)}, nil
	case "network.catalog":
		return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`[{"id":9002,"role":"nat","natPool":"192.168.9.0/24"}]`)}, nil
	case "get":
		return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`{"name":"vm-test","guid":"example","state":"Running","nics":[{"id":3569,"role":"nat","egress":17000000}]}`)}, nil
	}
	return h.provisionHub.Query(ctx, id, op)
}
func (h *rebuildHub) Submit(ctx context.Context, id int64, scope, key string, op hostwire.Operation) (hostcontrol.Task, error) {
	t, err := h.provisionHub.Submit(ctx, id, scope, key, op)
	if op.Action == "instance.create" {
		t.Result = json.RawMessage(`{"name":"vm-test","guid":"example","state":"Running","nics":[{"id":3569,"role":"nat","egress":0}]}`)
	}
	return t, err
}

func TestProvisionAppliesNATBandwidthWithStableRetryKey(t *testing.T) {
	h := &rebuildHub{}
	c := Client{Hub: h}
	vm := master.Instance{Name: "vm-test", ControllerHostID: 1, ControllerInstanceID: 3566, CPU: 4, MemoryMB: 4096, Network: map[string]any{
		"is_nat": true, "bandwidth": float64(17),
		"eth1":                 map[string]any{"ip": "192.168.9.62", "netmask": "255.255.255.0", "gateway": "192.168.9.1"},
		"_qz_creation_options": map[string]any{"managed_pool_id": 9001, "managed_network_id": 9002, "managed_nic_id": 3569, "managed_system_id": 3567},
	}}
	op := master.Operation{Action: "create", TaskID: "new", OS: "windows11-guest.vhdx", OSType: "windows", Password: "test-password"}
	for range 2 {
		if _, err := c.ExecuteManagedProvision(t.Context(), master.Node{Type: "hyperv"}, vm, op); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.operations) != 4 || h.operations[0].Action != "instance.create" || h.operations[1].Action != "network.enabled" || h.keys[1] != h.keys[3] {
		t.Fatalf("missing or unstable limit: %d operations", len(h.operations))
	}
	var p map[string]int64
	if err := json.Unmarshal(h.operations[1].Params, &p); err != nil || len(p) != 2 || p["attachmentId"] != 3569 || p["egressBitsSec"] != 17000000 {
		t.Fatalf("unexpected limit: %s", h.operations[1].Params)
	}
}

func TestRecreateUsesOriginalTemplateAndBindingsWithUnlimitedBandwidth(t *testing.T) {
	h := &rebuildHub{}
	c := Client{Hub: h}
	vm := master.Instance{Name: "vm-test", ControllerHostID: 1, ControllerInstanceID: 3566, State: "failed", OS: "windows11-guest.vhdx", OSType: "windows", CPU: 4, MemoryMB: 4096, DiskGB: 30, Network: map[string]any{
		"bandwidth":            float64(0),
		"eth1":                 map[string]any{"ip": "192.168.9.62", "netmask": "255.255.255.0", "gateway": "192.168.9.1"},
		"_qz_creation_options": map[string]any{"managed_pool_id": 9001, "managed_network_id": 9002, "managed_nic_id": 3569, "managed_system_id": 3567, "managed_data_id": 3568},
	}}
	op := master.Operation{Action: "recreate", TaskID: "retry", Password: "test-password"}
	for range 2 {
		_, err := c.ExecuteManagedProvision(context.Background(), master.Node{Type: "hyperv"}, vm, op)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(h.operations) != 2 || h.keys[0] != h.keys[1] || h.operations[0].Action != "instance.create" || h.operations[0].InstanceID != 3566 {
		t.Fatal("unstable rebuild")
	}
	var p struct {
		RebuildFailed                                   bool
		AttachmentID, DataDiskID, SystemDiskID, MediaID int
		InitialNetwork                                  struct{ CIDR string }
	}
	if json.Unmarshal(h.operations[0].Params, &p) != nil || !p.RebuildFailed || p.AttachmentID != 3569 || p.SystemDiskID != 3567 || p.DataDiskID != 3568 || p.MediaID != 4 || p.InitialNetwork.CIDR != "192.168.9.62/24" {
		t.Fatal(p)
	}
}

func (h *provisionHub) Submit(_ context.Context, _ int64, _, key string, op hostwire.Operation) (hostcontrol.Task, error) {
	h.operations = append(h.operations, op)
	h.keys = append(h.keys, key)
	return hostcontrol.Task{State: "succeeded", Result: json.RawMessage(`true`)}, nil
}

func (*provisionHub) Task(context.Context, int64, int64) (hostcontrol.Task, error) {
	panic("fixture tasks complete immediately")
}

func TestReinstallResumesWithStableKeysAndInitializesGuest(t *testing.T) {
	hub := &provisionHub{guestState: "online"}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2, Network: map[string]any{
		"eth1": map[string]any{"ip": "192.168.9.9", "netmask": "255.255.255.0", "mac": "00:11:22:33:44:55"},
	}}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	for range 2 {
		if _, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op); err != nil {
			t.Fatal(err)
		}
	}
	if len(hub.operations) != 10 {
		t.Fatalf("unexpected stages: %+v", hub.operations)
	}
	for i := 0; i < 5; i++ {
		if hub.keys[i] != hub.keys[i+5] {
			t.Fatalf("stage %d used a different retry key", i)
		}
	}
	for i, action := range []string{"power", "disk.reinstall", "power", "guest.password", "network.apply"} {
		if hub.operations[i].Action != action {
			t.Fatalf("stage %d: %s", i, hub.operations[i].Action)
		}
	}
}

func TestReinstallWaitsForGuestBeforeInitializing(t *testing.T) {
	hub := &provisionHub{guestState: "offline"}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	_, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op)
	var started interface{ MutationStarted() bool }
	if !errors.Is(err, domain.ErrGuestRestarting) || !errors.As(err, &started) || !started.MutationStarted() || len(hub.operations) != 3 {
		t.Fatalf("unexpected guest wait: %v, %+v", err, hub.operations)
	}
}

type crossOSHub struct {
	provisionHub
	legacy       bool
	static       bool
	configured   bool
	pve          bool
	noRecord     bool
	activateData bool
	vm           string
	guest        string
}

func (h *crossOSHub) Query(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	var result string
	switch op.Action {
	case "media.list":
		result = `{"items":[
			{"id":4,"ref":"image-4","kind":"image","name":"ubuntu-guest.vhdx","guestOs":"linux","generation":1,"virtualSize":32212254720,"systemId":"ubuntu","displayName":"Ubuntu","osType":"ubuntu"},
			{"id":5,"ref":"image-5","kind":"image","name":"win-guest.vhdx","guestOs":"windows","generation":1,"virtualSize":42949672960,"systemId":"win","displayName":"Windows"}
		]}`
		if h.pve {
			result = strings.ReplaceAll(result, ".vhdx", ".qcow2")
		}
	case "capabilities":
		if h.legacy {
			return h.provisionHub.Query(ctx, id, op)
		}
		result = `{"guest-bootstrap.v1":{"identityInjection":true,"crossOSReinstall":true}}`
		if h.activateData {
			result = `{"guest-bootstrap.v1":{"identityInjection":true,"crossOSReinstall":true,"windowsDataActivation":true}}`
		}
		if h.configured {
			result = `{"guest-bootstrap.v1":{"identityInjection":true,"crossOSReinstall":true,"configuredCrossOSReinstall":true}}`
		}
	case "get":
		result = h.vm
	case "instance.records":
		result = `[{"hostId":1,"id":2,"state":"ready"}]`
		if h.static {
			result = `[{"hostId":1,"id":3,"state":"ready"},{"hostId":1,"id":2,"state":"failed"}]`
		}
		if h.noRecord {
			result = `[]`
		}
	case "guest.status":
		result = `{"state":"online","environment":{"os":"` + h.guest + `"}}`
	default:
		return h.provisionHub.Query(ctx, id, op)
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(result)}, nil
}

func TestWindowsReinstallActivatesOnlyOneBoundDataDisk(t *testing.T) {
	const system = `{"id":4,"role":"system","size":42949672960}`
	const data = `,{"id":8,"role":"data","size":53687091200}`
	for _, tc := range []struct {
		name, extra       string
		capable, activate bool
	}{
		{"supported", data, true, true},
		{"old controller", data, false, false},
		{"system only", "", true, false},
		{"ambiguous", data + `,{"id":9,"role":"data","size":53687091200}`, true, false},
		{"unbound", `,{"role":"data","size":53687091200}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &crossOSHub{activateData: tc.capable, vm: `{"generation":1,"disks":[` + system + tc.extra + `]}`, guest: "windows"}
			client := Client{Hub: h}
			instance := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, OSType: "windows"}
			op := master.Operation{Action: "reinstall", TaskID: "task", OS: "win-guest.vhdx", OSType: "windows", Password: "test-password"}
			for range 2 {
				if _, err := client.ExecuteManagedProvision(t.Context(), master.Node{Type: "hyperv"}, instance, op); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.activate {
				if len(h.operations) != 8 {
					t.Fatalf("unexpected stages: %d", len(h.operations))
				}
				return
			}
			if len(h.operations) != 10 || h.operations[4].Action != "guest.activate-data" || h.keys[4] != h.keys[9] || h.operations[3].Action != "guest.password" {
				t.Fatalf("missing or unstable activation stage: %v", h.keys)
			}
			var payload map[string]int64
			if json.Unmarshal(h.operations[4].Params, &payload) != nil || len(payload) != 2 || payload["volumeId"] != 8 || payload["sizeBytes"] != 53687091200 {
				t.Fatalf("wrong data disk target: %s", h.operations[4].Params)
			}
			a, err := h.operations[4].Validate()
			if err != nil || !a.Mutation || a.Host {
				t.Fatalf("activation isn't an instance mutation: %+v %v", a, err)
			}
		})
	}
}

func TestReinstallAcrossGuestOS(t *testing.T) {
	const vm = `{"generation":1,"disks":[{"role":"data","size":1073741824},{"role":"system","size":42949672960}],"nics":[{"id":7,"mac":"001122334455"}]}`
	for _, tc := range []struct {
		from, image, to, guest, username string
	}{
		{"windows", "ubuntu-guest.vhdx", "ubuntu", "linux", "root"},
		{"ubuntu", "win-guest.vhdx", "windows", "windows", "Administrator"},
	} {
		t.Run(tc.from+"-to-"+tc.to, func(t *testing.T) {
			hub := &crossOSHub{vm: vm, guest: tc.guest}
			client := Client{Hub: hub}
			instance := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, OSType: tc.from, Network: map[string]any{
				"eth1": map[string]any{"ip": "192.168.9.9", "netmask": "255.255.255.0", "mac": "00:11:22:33:44:55"},
			}}
			op := master.Operation{Action: "reinstall", TaskID: "task", OS: tc.image, OSType: tc.to, Password: "password123"}
			result, err := client.ExecuteManagedProvision(t.Context(), master.Node{Type: "hyperv"}, instance, op)
			if err != nil || result.State != "running" || len(hub.operations) != 5 {
				t.Fatalf("state=%q, stages=%d, err=%v", result.State, len(hub.operations), err)
			}
			var disk struct{ GuestOS string }
			var account struct{ Username string }
			if json.Unmarshal(hub.operations[1].Params, &disk) != nil || disk.GuestOS != tc.guest ||
				json.Unmarshal(hub.operations[3].Params, &account) != nil || account.Username != tc.username ||
				hub.operations[4].Action != "network.apply" {
				t.Fatalf("wrong target: disk=%+v account=%+v", disk, account)
			}
		})
	}
}

func TestReinstallConfiguredImport(t *testing.T) {
	const guid = "16736dd6-79f3-4a17-a10e-f891662a2daa"
	const vm = `{"name":"vm","guid":"` + guid + `","generation":1,"disks":[{"id":4,"role":"system","size":42949672960}],"nics":[{"id":7,"mac":"001122334455"}]}`
	for _, tc := range []struct{ name, want string }{
		{"import", ""},
		{"old controller", "托管记录"},
		{"failed record", "托管记录"},
		{"wrong guid", "绑定"},
		{"wrong mac", "网卡"},
		{"unbound data disk", "磁盘"},
		{"standard binding", ""},
		{"pve binding", ""},
		{"wrong origin", "绑定"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &crossOSHub{vm: vm, configured: tc.name != "old controller", static: tc.name == "failed record", noRecord: tc.name != "failed record", guest: "windows"}
			instance := master.Instance{Name: "vm", ControllerHostID: 1, ControllerInstanceID: 2, ControllerVMID: guid, OS: "ubuntu", OSType: "ubuntu", Network: map[string]any{
				"_qz_hyperv_origin": guid,
				"eth1":              map[string]any{"ip": "192.168.9.9", "netmask": "255.255.255.0", "mac": "00:11:22:33:44:55"},
			}}
			switch tc.name {
			case "wrong guid":
				h.vm = strings.Replace(h.vm, guid, "f1b9f697-82f9-4037-9b80-4993e5f4bc59", 1)
			case "wrong mac":
				h.vm = strings.Replace(h.vm, "001122334455", "001122334456", 1)
			case "unbound data disk":
				h.vm = strings.Replace(h.vm, `"disks":[`, `"disks":[{"size":53687091200},`, 1)
			case "standard binding", "pve binding":
				delete(instance.Network, "_qz_hyperv_origin")
			case "wrong origin":
				instance.Network["_qz_hyperv_origin"] = "different-guid"
			}
			client := Client{Hub: h}
			op := master.Operation{Action: "reinstall", TaskID: "task", OS: "win-guest.vhdx", OSType: "windows", Password: "test-password"}
			platform := "hyperv"
			if tc.name == "pve binding" {
				platform = "kvm"
				h.pve = true
				op.OS = "win-guest.qcow2"
			}
			result, err := client.ExecuteManagedProvision(t.Context(), master.Node{Type: platform}, instance, op)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || len(h.operations) != 0 {
					t.Fatalf("preflight: %v, stages=%d", err, len(h.operations))
				}
				return
			}
			if err != nil || result.State != "running" || len(h.operations) != 5 || h.operations[4].Action != "network.apply" {
				t.Fatalf("state=%q, stages=%d, err=%v", result.State, len(h.operations), err)
			}
		})
	}
}

func TestReinstallPreflightAndGuestTransition(t *testing.T) {
	for _, tc := range []struct {
		name, vm, want string
	}{
		{"legacy", "", "升级控制器"},
		{"generation", `{"generation":2}`, "代次"},
		{"snapshot chain", `{"generation":1,"disks":[{"role":"system","size":42949672960,"parent":"base.vhdx"}]}`, "差分盘"},
		{"no system disk", `{"generation":1,"disks":[{"role":"data","size":85899345920}]}`, "系统盘容量"},
		{"too small", `{"generation":1,"disks":[{"role":"system","size":32212254720},{"role":"data","size":85899345920}]}`, "扩容系统盘"},
		{"wrong image group", "", "系统类型不匹配"},
		{"static", `{"generation":1,"disks":[{"role":"system","size":42949672960}]}`, "托管记录"},
		{"stale guest", `{"generation":1,"disks":[{"role":"system","size":42949672960}]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := &crossOSHub{vm: tc.vm, legacy: tc.name == "legacy", static: tc.name == "static", guest: "linux"}
			client := Client{Hub: hub}
			instance := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, OSType: "ubuntu"}
			op := master.Operation{Action: "reinstall", TaskID: "task", OS: "win-guest.vhdx", OSType: "windows", Password: "password123"}
			if tc.name == "wrong image group" {
				op.OS, op.OSType = "ubuntu-guest.vhdx", "debian"
			}
			_, err := client.ExecuteManagedProvision(t.Context(), master.Node{Type: "hyperv"}, instance, op)
			if tc.name == "stale guest" {
				if !errors.Is(err, domain.ErrGuestRestarting) || len(hub.operations) != 3 {
					t.Fatalf("initialized the old guest: %v, stages=%d", err, len(hub.operations))
				}
				return
			}
			var failure nodeError
			if !errors.As(err, &failure) || !failure.Rejected() || failure.MutationStarted() || !strings.Contains(err.Error(), tc.want) || len(hub.operations) != 0 {
				t.Fatalf("unexpected preflight: %v, stages=%d", err, len(hub.operations))
			}
		})
	}
}
