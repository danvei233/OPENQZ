package managednode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
	"openqz/internal/qz"
)

type HostHub interface {
	Query(context.Context, int64, hostwire.Operation) (hostwire.Outcome, error)
	Submit(context.Context, int64, string, string, hostwire.Operation) (hostcontrol.Task, error)
	Task(context.Context, int64, int64) (hostcontrol.Task, error)
}

type Client struct {
	*qz.Client
	Hub     HostHub
	History MonitorRepository
}

type nodeError struct {
	message  string
	cause    error
	rejected bool
	started  bool
	waiting  bool
}

func (e nodeError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.message
}
func (e nodeError) Unwrap() error          { return e.cause }
func (e nodeError) NodeDiagnostic() string { return e.Error() }
func (e nodeError) Rejected() bool         { return e.rejected }
func (e nodeError) MutationStarted() bool  { return e.started }

func failure(message string) error { return nodeError{message: message, rejected: true} }

func requestKey(hostID, instanceID int64, action, requestID string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("mmui/%d/%d/%s/%s", hostID, instanceID, action, requestID)))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// DeleteReceipt is deliberately read-only. A missing receipt must never result
// in another deletion, even across an upgrade, a restart or a binding change.
func (c *Client) DeleteReceipt(ctx context.Context, i master.Instance, task master.Task) (string, error) {
	reader, ok := c.Hub.(interface {
		TaskByKey(context.Context, int64, string) (hostcontrol.Task, error)
	})
	if !ok || task.CallbackKey == "" || task.Action != "delete" || i.ID != task.InstanceID || i.ControllerHostID <= 0 || i.ControllerInstanceID <= 0 {
		return "", master.ErrInvalid
	}
	key := requestKey(i.ControllerHostID, i.ControllerInstanceID, "instance.delete", task.CallbackKey)
	receipt, err := reader.TaskByKey(ctx, i.ControllerHostID, key)
	if err != nil {
		return "", err
	}
	if receipt.HostID != i.ControllerHostID || receipt.InstanceID != i.ControllerInstanceID || receipt.Action != "instance.delete" {
		return "", master.ErrConflict
	}
	switch receipt.State {
	case "succeeded":
		return "", nil
	case "failed":
		if receipt.Error == domain.ErrNotFound.Error() && i.ControllerVMID != "" && i.Network["_qz_hyperv_origin"] == i.ControllerVMID {
			return "", failure(domain.ErrImportedDeletion.Error())
		}
		return "", failure(receipt.Error)
	default:
		return domain.HostTaskWaiting(receipt.ID, receipt.State).Error(), nil
	}
}

func (c *Client) call(ctx context.Context, hostID, instanceID int64, action, requestID string, params any, target any) error {
	return c.invoke(ctx, hostID, instanceID, action, requestID, params, target, false)
}

// For durable steps the reconciler reads the same receipt on the next pass.
func (c *Client) invoke(ctx context.Context, hostID, instanceID int64, action, requestID string, params, target any, deferReceipt bool) error {
	if c.Hub == nil {
		return failure("新控制器连接服务尚未启用")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	op := hostwire.Operation{Action: action, InstanceID: instanceID, Params: raw}
	if params == nil {
		op.Params = json.RawMessage("{}")
	}
	info, err := hostwire.ActionInfo(action)
	if err != nil {
		return err
	}
	var result json.RawMessage
	if info.Mutation {
		if requestID == "" {
			requestID, err = hostwire.Random()
			if err != nil {
				return err
			}
		}
		key := requestKey(hostID, instanceID, action, requestID)
		task, err := c.Hub.Submit(ctx, hostID, "instance:"+strconv.FormatInt(instanceID, 10), key, op)
		if err != nil {
			return nodeError{message: err.Error()}
		}
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		waiting := func() error {
			return nodeError{cause: domain.HostTaskWaiting(task.ID, task.State), started: task.State == "running",
				waiting: task.ID > 0 && task.HostID == hostID && task.InstanceID == instanceID && task.Action == action}
		}
		for task.State == "queued" || task.State == "running" {
			if deferReceipt {
				return waiting()
			}
			select {
			case <-ctx.Done():
				return waiting()
			case <-ticker.C:
			}
			next, err := c.Hub.Task(ctx, hostID, task.ID)
			if err != nil {
				if ctx.Err() != nil {
					return waiting()
				}
				return nodeError{message: err.Error()}
			}
			task = next
		}
		if task.State != "succeeded" {
			if action == "nat.create" {
				if task.State == "failed" && task.Error == domain.ErrMappingConflict.Error() {
					return nodeError{cause: domain.ErrPortOccupied, rejected: true}
				}
				if task.State != "failed" || strings.Contains(task.Error, domain.ErrMappingUnconfirmed.Error()) || task.Error == domain.ErrMappingExists.Error() {
					return nodeError{message: task.Error, started: true}
				}
			}
			return failure(task.Error)
		}
		result = task.Result
	} else {
		outcome, err := c.Hub.Query(ctx, hostID, op)
		if err != nil {
			return nodeError{message: err.Error()}
		}
		if outcome.State != "succeeded" {
			return failure(outcome.Error)
		}
		result = outcome.Result
	}
	if target != nil {
		return json.Unmarshal(result, target)
	}
	return nil
}

func (c *Client) GuestStatus(ctx context.Context, node master.Node, instance master.Instance) (master.GuestServiceStatus, error) {
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return master.GuestServiceStatus{}, err
	}
	if hostID == 0 {
		return master.GuestServiceStatus{State: "not_configured", ReasonCode: "legacy_controller", ObservedAt: time.Now().UTC()}, nil
	}
	var status master.GuestServiceStatus
	err = c.call(ctx, hostID, instanceID, "guest.status", "", nil, &status)
	return status, err
}

type observation struct {
	Name     string  `json:"name"`
	GUID     string  `json:"guid"`
	State    string  `json:"state"`
	CPU      int     `json:"cpu"`
	CPUUsage float64 `json:"cpuUsage"`
	Memory   float64 `json:"memory"`
	Assigned float64 `json:"assigned"`
	NICs     []struct {
		ID     int64   `json:"id"`
		MAC    string  `json:"mac"`
		Role   string  `json:"role"`
		Egress *uint64 `json:"egress"`
	} `json:"nics"`
	Disks []observedDisk `json:"disks"`
}

func (c *Client) ControllerIdentity(ctx context.Context, hostID, instanceID int64) (string, string, error) {
	var observed observation
	err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed)
	return observed.Name, observed.GUID, err
}

// Choose the execution path before sending any mutation. A timeout, an
// offline agent or a trust failure must never trigger a second execution.
func (c *Client) awaitingGuest(ctx context.Context, node master.Node, i master.Instance) (bool, error) {
	if node.Type != "hyperv" || i.ControllerVMID == "" || i.Network["_qz_hyperv_origin"] != i.ControllerVMID || i.ControllerHostID <= 0 || i.ControllerInstanceID <= 0 {
		return false, nil
	}
	status, err := c.GuestStatus(ctx, node, i)
	if err != nil || status.State != "not_configured" || status.ReasonCode != "awaiting_enrollment" {
		return false, err
	}
	if _, err := c.Client.HyperVConsoleForGUID(ctx, node, i, i.ControllerVMID); err != nil {
		return false, err
	}
	return true, nil
}

func powerState(value string) string {
	switch strings.ToLower(value) {
	case "running", "on":
		return "running"
	case "off", "stopped":
		return "stopped"
	case "paused", "saved":
		return "paused"
	default:
		return strings.ToLower(value)
	}
}

func (c *Client) Execute(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return master.NodeResult{}, err
	}
	if hostID == 0 {
		return c.Client.Execute(ctx, node, instance, op)
	}
	action := "power"
	deferReceipt := false
	var params any
	switch op.Action {
	case "state":
		action = "get"
	case "delete":
		if instance.State == "failed" && managedOption(instance, "managed_system_id") > 0 {
			// A template or capacity rejection may precede all native allocation.
			var records []struct{ ID int64 }
			if err := c.call(ctx, hostID, 0, "instance.records", "", nil, &records); err != nil {
				return master.NodeResult{}, err
			}
			found := false
			for _, r := range records {
				if r.ID == instanceID {
					found = true
					break
				}
			}
			if !found {
				return master.NodeResult{State: instance.State}, nil
			}
		}
		action = "instance.delete"
		deferReceipt = instance.ControllerHostID > 0 && instance.ControllerInstanceID > 0 && op.TaskID != ""
		opts := map[string]any{"deleteStorage": true, "deleteBackups": true, "force": true}
		// Existing controllers decode arguments strictly. Supply the extra
		// identity only for imports, which older versions could not delete.
		if instance.ControllerVMID != "" && (managedOption(instance, "managed_system_id") == 0 || instance.Network["_qz_hyperv_origin"] == instance.ControllerVMID) {
			opts["vmId"] = instance.ControllerVMID
		}
		params = opts
	case "start", "unlock", "stop", "restart", "poweroff", "lock":
		power := map[string]string{"start": "start", "unlock": "start", "stop": "shutdown", "restart": "reboot", "poweroff": "force_off", "lock": "force_off"}[op.Action]
		params = map[string]any{"action": power}
	case "connect", "disconnect":
		var observed observation
		if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
			return master.NodeResult{}, err
		}
		for _, nic := range observed.NICs {
			if nic.ID <= 0 {
				continue
			}
			if err := c.call(ctx, hostID, instanceID, "network.enabled", op.TaskID+"/"+strconv.FormatInt(nic.ID, 10),
				map[string]any{"attachmentId": nic.ID, "enabled": op.Action == "connect"}, nil); err != nil {
				return master.NodeResult{}, err
			}
		}
		return master.NodeResult{State: instance.State}, nil
	case "update":
		return c.updateInstance(ctx, hostID, instanceID, instance, op)
	case "reset_network", "set_ips":
		if legacy, err := c.awaitingGuest(ctx, node, instance); err != nil {
			return master.NodeResult{}, err
		} else if legacy {
			return c.Client.Execute(ctx, node, instance, op)
		}
		return c.applyNetwork(ctx, node, instance, op)
	case "create_snapshot", "create_backup", "restore_snapshot", "restore_backup", "remove_snapshot", "remove_backup", "delete_snapshot", "delete_backup":
		parts := strings.SplitN(op.Action, "_", 2)
		if parts[0] == "remove" {
			parts[0] = "delete"
		}
		action = parts[1] + "." + parts[0]
		deferReceipt = op.TaskID != ""
		id, err := strconv.ParseInt(op.RecoveryPointID, 10, 64)
		if err != nil || id <= 0 {
			return master.NodeResult{}, failure("恢复点 ID 无效")
		}
		values := map[string]any{"id": id}
		if action == "backup.restore" {
			var current observation
			if err := c.call(ctx, hostID, instanceID, "get", "", nil, &current); err != nil {
				return master.NodeResult{}, err
			}
			for _, disk := range current.Disks {
				if disk.Role == "system" && disk.ID > 0 {
					values["volumeId"] = disk.ID
				}
			}
			if values["volumeId"] == nil {
				return master.NodeResult{}, failure("未找到可恢复的系统盘")
			}
		}
		if action == "snapshot.create" {
			values["name"] = op.RecoveryPointName
			values["consistency"] = "standard"
		}
		params = values
	default:
		return master.NodeResult{}, nodeError{cause: domain.UnsupportedOperation(op.Action), rejected: true}
	}
	var target any
	var observed observation
	if action == "get" {
		target = &observed
	}
	if err := c.invoke(ctx, hostID, instanceID, action, op.TaskID, params, target, deferReceipt); err != nil {
		// Only a matching durable receipt is safe to acknowledge.
		if e, ok := err.(nodeError); ok && e.waiting && deferReceipt {
			return master.NodeResult{Pending: true}, nil
		}
		return master.NodeResult{}, err
	}
	if action == "power" || action == "update" {
		if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
			return master.NodeResult{}, err
		}
	}
	state := powerState(observed.State)
	if op.Action == "lock" && state == "stopped" {
		state = "locked"
	}
	if state == "" && action != "get" {
		state = instance.State
	}
	return master.NodeResult{State: state}, nil
}

func (c *Client) PortalOperation(ctx context.Context, node master.Node, instance master.Instance, action string, input map[string]any) (map[string]any, error) {
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return nil, err
	}
	if hostID == 0 {
		if action == "guest-failover-get" {
			return map[string]any{"supported": false}, nil
		}
		if action == "guest-failover-set" || action == "guest-grow-root" {
			return nil, master.ErrInvalid
		}
		return c.Client.PortalOperation(ctx, node, instance, action, input)
	}
	requestID, _ := input["_taskId"].(string)
	switch action {
	case "guest-grow-root":
		var result map[string]any
		err := c.call(ctx, hostID, instanceID, "guest.grow-root", requestID, nil, &result)
		return result, err
	case "guest-terminal":
		var value any
		err := c.call(ctx, hostID, instanceID, "guest.terminal", "", input, &value)
		return map[string]any{"result": value}, err
	case "guest-failover-get":
		result := map[string]any{}
		err := c.call(ctx, hostID, instanceID, "guest.failover.get", "", nil, &result)
		return result, err
	case "guest-failover-set":
		params := make(map[string]any, len(input))
		for key, value := range input {
			if key != "_taskId" {
				params[key] = value
			}
		}
		result := map[string]any{}
		err := c.call(ctx, hostID, instanceID, "guest.failover.set", requestID, params, &result)
		return result, err
	case "thumbnail":
		var result map[string]any
		err := c.call(ctx, hostID, instanceID, "thumbnail", "", nil, &result)
		return result, err
	case "sync-time":
		enabled, ok := input["enabled"].(bool)
		if !ok {
			return nil, master.ErrInvalid
		}
		var result map[string]any
		err := c.call(ctx, hostID, instanceID, action, requestID, map[string]bool{"enabled": enabled}, &result)
		return result, err
	case "monitor":
		var probe struct {
			CPU        *float64 `json:"cpuMilliPercent"`
			MemoryUsed *float64 `json:"memoryUsedBytes"`
			MemoryMax  *float64 `json:"memoryMaxBytes"`
			Disks      []struct {
				Read  *float64 `json:"readBytesSec"`
				Write *float64 `json:"writeBytesSec"`
			} `json:"disks"`
			Interfaces []struct {
				Rx *float64 `json:"rxBytesSec"`
				Tx *float64 `json:"txBytesSec"`
			} `json:"interfaces"`
		}
		if err := c.call(ctx, hostID, instanceID, "probe", "", nil, &probe); err != nil {
			return nil, err
		}
		result := map[string]any{}
		if probe.CPU != nil {
			result["cpu"] = *probe.CPU / 1000
		}
		if probe.MemoryUsed != nil && probe.MemoryMax != nil && *probe.MemoryMax > 0 {
			result["memory"] = *probe.MemoryUsed * 100 / *probe.MemoryMax
		}
		var ioBytes float64
		hasIO := false
		for _, disk := range probe.Disks {
			if disk.Read != nil {
				ioBytes += *disk.Read
				hasIO = true
			}
			if disk.Write != nil {
				ioBytes += *disk.Write
				hasIO = true
			}
		}
		if hasIO {
			result["diskIoMBps"] = ioBytes / (1024 * 1024)
		}
		var rx, tx float64
		hasNetwork := false
		for _, link := range probe.Interfaces {
			if link.Rx != nil {
				rx += *link.Rx
				hasNetwork = true
			}
			if link.Tx != nil {
				tx += *link.Tx
				hasNetwork = true
			}
		}
		if hasNetwork {
			result["NetworkStats"] = map[string]any{"BytesReceivedPersec": rx, "BytesSentPersec": tx}
		}
		return result, nil
	case "vnc":
		if c.Client == nil {
			return nil, failure("未配置 Hyper-V 控制台网关")
		}
		var observed observation
		if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
			return nil, err
		}
		instance.Name = observed.Name
		return c.Client.PortalVNCForGUID(ctx, node, instance, observed.GUID, input)
	case "password":
		username := "root"
		if strings.EqualFold(instance.OSType, "windows") {
			username = "Administrator"
		}
		password, _ := input["password"].(string)
		if len(password) < 8 || len(password) > 128 || strings.ContainsAny(password, "\x00\r\n") {
			return nil, master.ErrInvalid
		}
		if legacy, err := c.awaitingGuest(ctx, node, instance); err != nil {
			return nil, err
		} else if legacy {
			return c.Client.PortalOperation(ctx, node, instance, action, input)
		}
		err = c.call(ctx, hostID, instanceID, "guest.password", requestID, map[string]any{"username": username, "password": password}, nil)
	case "iso-list":
		refresh, _ := input["refresh"].(bool)
		catalog, err := c.media(ctx, hostID, refresh)
		if err != nil {
			return nil, err
		}
		items := []string{}
		for _, media := range registeredMedia(catalog, "iso", "") {
			items = append(items, media.Name)
		}
		return map[string]any{"items": items, "supported": true}, nil
	case "iso-mount":
		name, _ := input["iso"].(string)
		params := map[string]any{}
		if name != "" {
			catalog, err := c.media(ctx, hostID, true)
			if err != nil {
				return nil, err
			}
			for _, media := range registeredMedia(catalog, "iso", "") {
				if media.Name == name {
					params["mediaId"], params["mediaRef"] = media.ID, media.Ref
					break
				}
			}
			if len(params) == 0 {
				return nil, failure("宿主机媒体目录中未找到 ISO: " + name)
			}
		}
		err = c.call(ctx, hostID, instanceID, "dvd", requestID, params, nil)
	case "boot-order":
		boot, _ := input["boot"].(string)
		devices := []string{"disk", "dvd", "network"}
		if boot == "CD" {
			devices = []string{"dvd", "disk", "network"}
		} else if boot != "IDE" {
			return nil, master.ErrInvalid
		}
		err = c.call(ctx, hostID, instanceID, "boot", requestID, map[string]any{"devices": devices}, nil)
	case "history-cpu", "history-memory", "history-network":
		var localHistory map[string]any
		if c.History != nil {
			var historyErr error
			localHistory, historyErr = c.monitorHistory(ctx, instance.ID, action)
			if historyErr != nil {
				return nil, historyErr
			}
			if items, ok := localHistory["items"].([]map[string]any); ok && len(items) > 0 {
				return localHistory, nil
			}
		}
		if c.Client == nil || node.Type != "hyperv" || node.APIKey == "" {
			if localHistory != nil {
				return localHistory, nil
			}
			return map[string]any{"items": []any{}, "supported": false}, nil
		}
		var observed observation
		if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
			if localHistory != nil {
				return localHistory, nil
			}
			return nil, err
		}
		instance.Name = observed.Name
		if _, err := c.Client.HyperVConsoleForGUID(ctx, node, instance, observed.GUID); err != nil {
			if localHistory != nil {
				return localHistory, nil
			}
			return nil, err
		}
		result, err := c.Client.PortalOperation(ctx, node, instance, action, input)
		if err != nil && localHistory != nil {
			return localHistory, nil
		}
		return result, err
	default:
		return nil, nodeError{cause: domain.UnsupportedOperation(action), rejected: true}
	}
	return map[string]any{"ok": err == nil}, err
}

type mediaItem struct {
	ID                                                              int64 `json:"id"`
	Ref, Kind, Name, GuestOS, SystemID, DisplayName, OSType, OSFrom string
	Generation                                                      int
	VirtualSize                                                     uint64
}

func (c *Client) media(ctx context.Context, hostID int64, refresh bool) ([]mediaItem, error) {
	var catalog struct {
		Items []mediaItem `json:"items"`
	}
	params := map[string]bool{"refresh": refresh}
	err := c.call(ctx, hostID, 0, "media.list", "", params, &catalog)
	return catalog.Items, err
}

var _ master.NodeClient = (*Client)(nil)
