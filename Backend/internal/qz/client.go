package qz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"openqz/internal/master"
)

const maxNodeResponse = 64 << 10

// CallbackPath is the callback endpoint requested by OpenQZ.
const CallbackPath = "/api/callback/index"

// Client speaks the legacy QZ member-node API used by the existing master.
type Client struct {
	callbackURL string
	httpClient  *http.Client
}

func New(callbackURL string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// QZ endpoints use private node routes and a per-node key. A proxy set
	// globally for other services must never intercept their requests.
	transport.Proxy = nil
	return &Client{
		callbackURL: strings.TrimRight(callbackURL, "/"),
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type nodeError struct {
	message         string
	rejected        bool
	status          int
	nodeCode        bool
	diagnostic      string
	instanceMissing bool
}

func (e nodeError) Error() string          { return e.message }
func (e nodeError) Rejected() bool         { return e.rejected }
func (e nodeError) NodeDiagnostic() string { return e.diagnostic }
func (e nodeError) InstanceMissing() bool  { return e.instanceMissing }

func notSent(message, reason string) nodeError {
	return nodeError{message: message, rejected: true, diagnostic: "请求未下发：" + reason}
}

func (c *Client) Execute(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	if node.Type != "kvm" && node.Type != "hyperv" {
		return master.NodeResult{}, notSent("unsupported QZ node type", "节点类型不支持")
	}
	if node.APIKey == "" {
		return master.NodeResult{}, notSent("QZ node API key is empty", "未配置节点密钥")
	}
	if op.Action == "reset_network" {
		return c.resetNetwork(ctx, node, instance)
	}
	if op.Action == "set_ips" {
		return c.setInstanceIPs(ctx, node, instance)
	}
	if op.Action == "create" || op.Action == "recreate" || op.Action == "reinstall" || op.Action == "update" || op.Action == "delete" || recoveryPointAction(op.Action) {
		return c.executeAsync(ctx, node, instance, op)
	}
	return c.executeSync(ctx, node, instance, op)
}

func (c *Client) executeAsync(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	action := op.Action
	if action == "create" || action == "recreate" {
		action = "create_vps"
	}
	if action == "update" {
		action = "update_vps"
	}
	if action == "delete" {
		action = "remove_vps"
	}
	var (
		path     string
		envelope map[string]any
		payload  any
	)
	switch node.Type {
	case "kvm":
		path = "/api/v1/vhost/createTask"
		payload = kvmTask(instance, node.Options, op)
		if op.Action == "delete" || op.Action == "update" {
			payload = managementTask(node, instance, op)
		}
		if recoveryPointAction(op.Action) {
			payload = recoveryPointTask(node, instance, op)
		}
		envelope = map[string]any{
			"data":           mustJSONString(payload),
			"action":         action,
			"callback_param": op.TaskID,
			"state":          1,
			"callback_api":   c.callbackURL,
			// Current KVM nodes bind these untagged Go fields.
			"callbackApi": c.callbackURL,
			"callbackUrl": CallbackPath,
		}
	case "hyperv":
		path = "/api/qzcloud/CreateHyperVTask"
		payload = hyperVTask(instance, node.Options, op)
		if op.Action == "delete" || op.Action == "update" {
			payload = managementTask(node, instance, op)
		}
		if recoveryPointAction(op.Action) {
			payload = recoveryPointTask(node, instance, op)
		}
		envelope = map[string]any{
			"data":           payload,
			"action":         action,
			"callback_param": op.TaskID,
			"state":          "1",
			// Hyper-V posts directly to this URL.
			"callback_api": c.callbackURL + CallbackPath,
		}
	}
	if _, err := c.post(ctx, node, path, envelope, op.Password); err != nil {
		return master.NodeResult{}, err
	}
	return master.NodeResult{Pending: true}, nil
}

func recoveryPointAction(action string) bool {
	switch action {
	case "create_snapshot", "restore_snapshot", "remove_snapshot", "create_backup", "restore_backup", "remove_backup":
		return true
	default:
		return false
	}
}

func recoveryPointTask(node master.Node, instance master.Instance, op master.Operation) map[string]any {
	payload := map[string]any{"name": op.RecoveryPointName}
	if node.Type == "kvm" {
		payload["host_name"] = instance.Name
		if strings.HasSuffix(op.Action, "_backup") {
			payload["backup_path"] = value(node.Options, "backup_path", "")
		}
	} else {
		payload["vm_name"] = instance.Name
		if strings.HasSuffix(op.Action, "_backup") {
			payload["back_dir"] = value(node.Options, "backup_path", "")
		}
	}
	return payload
}

func managementTask(node master.Node, instance master.Instance, op master.Operation) map[string]any {
	options := node.Options
	if node.Type == "kvm" {
		if op.Action == "delete" {
			params := map[string]any{
				"host_name": instance.Name, "backup_path": value(options, "backup_path", ""),
				"data_path": value(options, "data_path", ""), "os_path": value(options, "os_path", ""),
			}
			if truth(value(options, "del_type", 0)) {
				params["move"] = 1
			}
			return params
		}
		params := map[string]any{
			"host_name": instance.Name, "data_path": value(options, "data_path", ""),
			"cpu": op.CPU, "cpu_limit": value(options, "cpu_limit", 100),
			"memory": op.MemoryMB, "host_data": op.DiskGB,
			"os_read": value(options, "os_read", 0), "os_write": value(options, "os_write", 0),
			"data_read": value(options, "data_read", 0), "data_write": value(options, "data_write", 0),
			"os_iops": value(options, "os_iops_max", 0), "data_iops": value(options, "data_iops_max", 0),
			"bandwidth_in":  value(options, "bandwidth_in", 100),
			"bandwidth_out": value(instance.Network, "bandwidth", 0),
		}
		if size := value(options, "os_size", 0); fmt.Sprint(size) != "0" {
			params["os_size"] = size
		}
		if vnc, exists := options["is_vnc"]; exists {
			params["is_vnc"] = vnc
		}
		return params
	}
	if op.Action == "delete" {
		params := map[string]any{"vm_name": instance.Name, "back_dir": value(options, "backup_path", "")}
		if truth(value(options, "del_type", 0)) {
			params["move"] = 1
		}
		return params
	}
	minMemory := any(0)
	if truth(value(options, "memory_dynamic", 0)) {
		minMemory = value(options, "ram_start", 0)
	}
	osIOPS := value(options, "os_disk_maxiops", 0)
	dataIOPS := value(options, "data_disk_maxiops", 0)
	params := map[string]any{
		"vm_name": instance.Name, "vcpus": op.CPU, "cpu_limit": value(options, "cpu_limit", 100),
		"max_memory_mb": op.MemoryMB, "min_memory_mb": minMemory,
		"max_iops": dataIOPS, "min_iops": dataIOPS, "data_size": op.DiskGB,
		"data_path": instance.Name + "_data1.vhdx", "band_width": value(instance.Network, "bandwidth", 0),
		"inlimit": value(options, "bandwidth_in", 0), "os_min_iops": osIOPS, "os_max_iops": osIOPS,
		"vir_extensions": nestedVirtualization(options),
	}
	if size := value(options, "os_size", 0); fmt.Sprint(size) != "0" {
		params["os_size"] = size
	}
	addHyperVGPU(params, options)
	return params
}

func (c *Client) executeSync(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	if node.Type == "kvm" {
		path, ok := map[string]string{
			"start":      "/api/v1/vhost/start",
			"stop":       "/api/v1/vhost/shutdown",
			"poweroff":   "/api/v1/vhost/powerOff",
			"lock":       "/api/v1/vhost/powerOff",
			"unlock":     "/api/v1/vhost/start",
			"restart":    "/api/v1/vhost/restart",
			"state":      "/api/v1/vhost/getStateVirtual",
			"disconnect": "/api/v1/vhost/closeNetwork",
			"connect":    "/api/v1/vhost/openNetwork",
		}[op.Action]
		if !ok {
			return master.NodeResult{}, notSent("unsupported KVM operation", "节点操作不支持")
		}
		reply, err := c.post(ctx, node, path, map[string]any{"host_name": instance.Name}, op.Password)
		if err != nil {
			return master.NodeResult{}, err
		}
		if op.Action == "state" {
			status := nestedString(reply, "data", "status")
			switch strings.ToLower(status) {
			case "running", "started", "on":
				return master.NodeResult{State: "running"}, nil
			case "stopped", "shutdown", "off":
				return master.NodeResult{State: "stopped"}, nil
			default:
				return master.NodeResult{}, errors.New("KVM state response is missing a supported status")
			}
		}
		switch op.Action {
		case "start", "stop", "poweroff", "lock", "unlock":
			// Acknowledgement precedes the node's actual power transition.
			return master.NodeResult{Pending: true}, nil
		}
		if op.Action == "disconnect" {
			return master.NodeResult{State: instance.State}, nil
		}
		if op.Action == "connect" {
			return master.NodeResult{State: instance.State}, nil
		}
		return master.NodeResult{State: "running"}, nil
	}

	if op.Action == "disconnect" || op.Action == "connect" {
		commandState := 2
		if op.Action == "connect" {
			commandState = 1
		}
		if _, err := c.post(ctx, node, "/api/qzcloud/SetVmNicsStateHyperV", map[string]any{
			"vm_name": instance.Name,
			"state":   commandState,
			"vlanid":  value(instance.Network, "vlanid1", ""),
		}, op.Password); err != nil {
			return master.NodeResult{}, err
		}
		return master.NodeResult{State: instance.State}, nil
	}

	if op.Action == "state" {
		reply, err := c.post(ctx, node, "/api/qzcloud/GetVmState", map[string]any{"vm_name": instance.Name}, op.Password)
		if err != nil {
			return master.NodeResult{}, err
		}
		state := nestedString(reply, "data", "state")
		switch strings.ToLower(state) {
		case "running", "started", "on":
			return master.NodeResult{State: "running"}, nil
		case "stopped", "shutdown", "off":
			return master.NodeResult{State: "stopped"}, nil
		default:
			return master.NodeResult{}, errors.New("Hyper-V state response is missing a supported state")
		}
	}

	if op.Action == "restart" {
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		current, err := c.post(probe, node, "/api/qzcloud/GetVmState", map[string]any{"vm_name": instance.Name}, op.Password)
		cancel()
		if err != nil {
			failure := nodeError{message: "Hyper-V state check before restart failed: " + err.Error(), rejected: true, diagnostic: "重启未下发：读取实例状态失败"}
			var reply nodeError
			if errors.As(err, &reply) && reply.diagnostic != "" {
				failure.diagnostic += "，" + reply.diagnostic
			}
			return master.NodeResult{}, failure
		}
		state := strings.ToLower(nestedString(current, "data", "state"))
		if state != "stopped" && state != "shutdown" && state != "off" && state != "running" && state != "started" && state != "on" {
			return master.NodeResult{}, nodeError{message: "Hyper-V state response is missing a supported state", rejected: true, diagnostic: "重启未下发：节点未返回可用状态"}
		}
		commandState := 11
		if state == "stopped" || state == "shutdown" || state == "off" {
			commandState = 2
		}
		if _, err := c.post(ctx, node, "/api/qzcloud/SetStateHyperV", map[string]any{"vm_name": instance.Name, "state": commandState}, op.Password); err != nil {
			return master.NodeResult{}, err
		}
		return master.NodeResult{State: "running"}, nil
	}

	commandState, ok := map[string]int{"start": 2, "stop": 4, "poweroff": 3, "lock": 3, "unlock": 2}[op.Action]
	if !ok {
		return master.NodeResult{}, notSent("unsupported Hyper-V operation", "节点操作不支持")
	}
	if _, err := c.post(ctx, node, "/api/qzcloud/SetStateHyperV", map[string]any{"vm_name": instance.Name, "state": commandState}, op.Password); err != nil {
		return master.NodeResult{}, err
	}
	return master.NodeResult{Pending: true}, nil
}

func (c *Client) post(ctx context.Context, node master.Node, path string, body any, password string) (map[string]any, error) {
	base, err := url.Parse(strings.TrimRight(node.URL, "/"))
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, notSent("invalid QZ node URL", "节点地址无效")
	}
	base.Path = strings.TrimRight(base.Path, "/") + path
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, notSent("encode QZ node request", "参数编码失败")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, notSent("build QZ node request", "节点请求构造失败")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("apikey", node.APIKey)
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	response, err := c.httpClient.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil {
		diagnostic := "节点连接中断"
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			diagnostic = "请求节点超时"
		} else if cause := master.NodeResponseMessage(safeTransportError(err), node.APIKey, password); cause != "" {
			diagnostic += "：" + cause
		}
		// Before GotConn the direct transport has no HTTP connection on
		// which to send this request. After that point, read/write failures
		// provide no proof of what the node did, so retain reservations.
		if !connected.Load() {
			return nil, notSent("QZ node request not sent: "+safeTransportError(err), diagnostic)
		}
		return nil, nodeError{message: "QZ node request failed: " + safeTransportError(err), diagnostic: diagnostic}
	}
	defer response.Body.Close()
	responseLimit := int64(maxNodeResponse)
	if path == "/api/v1/vhost/thumbnailHost" || path == "/api/qzcloud/GetThumbnailImageHyperV" || strings.HasSuffix(path, "History") {
		responseLimit = 2 << 20
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, responseLimit))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var errorReply map[string]any
		// A status rejection remains conclusive when its body is interrupted.
		// Only a complete response can establish a legacy protocol failure.
		if readErr == nil {
			_ = json.Unmarshal(raw, &errorReply)
		}
		code, nodeCode := responseCode(errorReply["code"])
		message, _ := errorReply["msg"].(string)
		diagnostic := fmt.Sprintf("节点 HTTP %d", response.StatusCode)
		if nodeCode {
			diagnostic += fmt.Sprintf("（节点应答码 %d）", code)
		}
		if readErr != nil {
			diagnostic += "（应答读取中断）"
		} else {
			diagnostic = appendNodeMessage(diagnostic, responseMessage(raw), node.APIKey, password)
		}
		return nil, nodeError{
			message:    diagnostic,
			rejected:   (response.StatusCode >= 400 && response.StatusCode < 500) || (nodeCode && code != 200),
			status:     response.StatusCode,
			nodeCode:   nodeCode,
			diagnostic: diagnostic,
			instanceMissing: node.Type == "hyperv" && path == "/api/qzcloud/GetVmState" &&
				response.StatusCode == http.StatusNotImplemented && nodeCode && code == 0 &&
				strings.TrimSpace(message) == "Unable to find the Virtual Machine.",
		}
	}
	if readErr != nil {
		return nil, nodeError{message: "read QZ node response", diagnostic: "节点应答读取中断"}
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		diagnostic := appendNodeMessage("节点应答格式异常", responseMessage(raw), node.APIKey, password)
		return nil, nodeError{message: diagnostic, diagnostic: diagnostic}
	}
	code, ok := responseCode(reply["code"])
	if !ok {
		diagnostic := appendNodeMessage("节点应答缺少有效状态码", responseMessage(raw), node.APIKey, password)
		return nil, nodeError{message: diagnostic, diagnostic: diagnostic}
	}
	if code != 200 {
		diagnostic := appendNodeMessage(fmt.Sprintf("节点应答码 %d", code), responseMessage(raw), node.APIKey, password)
		return nil, nodeError{
			message:    diagnostic,
			rejected:   true,
			diagnostic: diagnostic,
		}
	}
	return reply, nil
}

func responseCode(value any) (int64, bool) {
	switch code := value.(type) {
	case json.Number:
		n, err := code.Int64()
		return n, err == nil
	case float64:
		return int64(code), code == float64(int64(code))
	case string:
		n, err := strconv.ParseInt(code, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func nestedString(value map[string]any, parent, key string) string {
	object, ok := value[parent].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := object[key].(string)
	return strings.TrimSpace(text)
}

func responseMessage(raw []byte) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	case '{':
		var reply map[string]any
		if json.Unmarshal(raw, &reply) == nil {
			for _, field := range []string{"msg", "message", "error", "detail"} {
				if message, ok := reply[field].(string); ok && strings.TrimSpace(message) != "" {
					return message
				}
			}
		}
	case '[':
	default:
		return string(raw)
	}
	return ""
}

func appendNodeMessage(diagnostic, message string, secrets ...string) string {
	if detail := master.NodeResponseMessage(message, secrets...); detail != "" {
		return diagnostic + "：" + detail
	}
	return diagnostic
}

func safeTransportError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func kvmTask(instance master.Instance, options map[string]any, op master.Operation) map[string]any {
	eth1 := object(instance.Network["eth1"])
	eth2 := object(instance.Network["eth2"])
	osName, osType := requestedOS(instance, op)
	params := map[string]any{
		"host_name":     instance.Name,
		"password":      op.Password,
		"template_path": value(options, "template_path", ""),
		"data_path":     value(options, "data_path", ""),
		"os_path":       value(options, "os_path", ""),
		"os_type":       osType,
		"os_name":       osName,
		"ip":            value(eth1, "ip", ""),
		"gateway":       value(eth1, "gateway", ""),
		"netmask":       value(eth1, "netmask", ""),
		"dns1":          value(eth1, "dns1", value(options, "dns1", "")),
		"dns2":          value(eth1, "dns2", value(options, "dns2", "")),
		"mac":           value(eth1, "mac", ""),
		"ip1":           value(eth2, "ip", ""),
		"gateway1":      "",
		"netmask1":      value(eth2, "netmask", ""),
		"mac1":          value(eth2, "mac", ""),
	}
	// The live QZ driver omits this optional field for a single address.
	// Retain additional addresses when they are configured.
	switch addresses := eth1["attachip"].(type) {
	case []any:
		if len(addresses) > 0 {
			params["attachip"] = addresses
		}
	case []map[string]any:
		if len(addresses) > 0 {
			params["attachip"] = addresses
		}
	}
	if size := number(options["os_size"]); size != nil && *size > 20 {
		params["os_size"] = options["os_size"]
	}
	if op.Action == "reinstall" {
		return params
	}
	params["otherip"] = value(instance.Network, "otherip", []any{})
	params["cpu"] = instance.CPU
	params["cpu_limit"] = value(options, "cpu_limit", 100)
	params["memory"] = instance.MemoryMB
	params["host_data"] = instance.DiskGB
	params["os_iops"] = value(options, "os_iops_max", 0)
	params["os_read"] = value(options, "os_read", 0)
	params["os_write"] = value(options, "os_write", 0)
	primarySwitch := kvmBridge(options, "switch1", "vmbr0")
	if truth(value(instance.Network, "is_nat", false)) {
		primarySwitch = kvmBridge(options, "switch3", "vmbr2")
	}
	params["switch_name1"] = primarySwitch
	params["switch_name2"] = kvmBridge(options, "switch2", "vmbr1")
	params["data_iops"] = value(options, "data_iops_max", 0)
	params["data_read"] = value(options, "data_read", 0)
	params["data_write"] = value(options, "data_write", 0)
	params["open_gpu"] = 0
	params["mdevid"] = 0
	if truth(value(options, "open_gpu", false)) {
		params["open_gpu"] = 1
		params["mdevid"] = value(options, "mdevid", 0)
	}
	params["vir_extensions"] = 0
	if nestedVirtualization(options) {
		params["vir_extensions"] = 1
	}
	params["bandwidth_in"] = value(options, "bandwidth_in", 100)
	params["bandwidth_out"] = value(instance.Network, "bandwidth", 0)
	params["is_vnc"] = value(options, "is_vnc", 1)
	if op.Action == "recreate" {
		params["re_create"] = 1
	}
	return params
}

func kvmBridge(options map[string]any, key, fallback string) string {
	configured, _ := options[key].(string)
	if bridge := strings.TrimSpace(configured); bridge != "" {
		return bridge
	}
	return fallback
}

func hyperVTask(instance master.Instance, options map[string]any, op master.Operation) map[string]any {
	networks := hyperVNetworks(instance.Network, options, op.Action == "create" || op.Action == "recreate")
	osName, osType := requestedOS(instance, op)
	params := map[string]any{
		"vm_name":       instance.Name,
		"name":          instance.Name,
		"password":      op.Password,
		"template_path": value(options, "template_path", ""),
		"vhd_path":      value(options, "data_path", ""),
		"os_type":       osType,
		"os_name":       windowsVHD(osName),
		"network":       networks,
	}
	if size := number(options["os_size"]); size != nil && *size > 20 {
		params["os_size"] = options["os_size"]
	}
	if op.Action == "reinstall" {
		return params
	}
	params["otherip"] = hyperVAdditionalIPs(instance.Network["otherip"])
	params["vcpus"] = instance.CPU
	params["cpu_limit"] = fmt.Sprint(value(options, "cpu_limit", 100))
	params["os_vhd_path"] = value(options, "os_path", "")
	if truth(value(options, "diff_disk", false)) {
		params["diff_disk"] = 1
	}
	params["max_memory_mb"] = instance.MemoryMB
	params["min_memory_mb"] = 0
	if truth(value(options, "memory_dynamic", false)) {
		params["min_memory_mb"] = value(options, "ram_start", 0)
	}
	params["os_min_iops"] = value(options, "os_disk_maxiops", 0)
	params["os_max_iops"] = value(options, "os_disk_maxiops", 0)
	params["max_iops"] = value(options, "data_disk_maxiops", 0)
	params["min_iops"] = value(options, "data_disk_maxiops", 0)
	params["data_size"] = instance.DiskGB
	params["vir_extensions"] = nestedVirtualization(options)
	addHyperVGPU(params, options)
	if op.Action == "recreate" {
		params["re_create"] = 1
	}
	if value(options, "node_name", "") != "" && value(options, "mscluster_name", "") != "" {
		params["node_name"] = options["node_name"]
		params["mscluster_name"] = options["mscluster_name"]
	}
	return params
}

// Hyper-V consumes otherip as a comma-separated string even when no IPs are set.
func hyperVAdditionalIPs(raw any) string {
	switch values := raw.(type) {
	case string:
		return strings.TrimSpace(values)
	case []string:
		return strings.Join(values, ",")
	case []any:
		addresses := make([]string, 0, len(values))
		for _, entry := range values {
			if address, ok := entry.(map[string]any); ok {
				entry = address["ip"]
			}
			if address, ok := entry.(string); ok && net.ParseIP(strings.TrimSpace(address)) != nil {
				addresses = append(addresses, strings.TrimSpace(address))
			}
		}
		return strings.Join(addresses, ",")
	default:
		return ""
	}
}

func nestedVirtualization(options map[string]any) bool {
	if metal, exists := options["metal"]; exists {
		return fmt.Sprint(metal) == "2"
	}
	return truth(value(options, "vir_extensions", false))
}

func addHyperVGPU(params, options map[string]any) {
	resolution := value(options, "resolution", 0)
	capacity := value(options, "gpu_capacity", 0)
	if fmt.Sprint(resolution) != "0" && fmt.Sprint(capacity) != "0" {
		params["maximum_screen"] = resolution
		params["ram_size"] = capacity
	}
}

func hyperVNetworks(network map[string]any, options map[string]any, includeLimits bool) []map[string]any {
	result := make([]map[string]any, 0, 2)
	for index, name := range []string{"eth1", "eth2"} {
		nic := object(network[name])
		if len(nic) == 0 {
			continue
		}
		item := map[string]any{
			"ip":          value(nic, "ip", ""),
			"gateway":     "",
			"netmask":     value(nic, "netmask", ""),
			"band_width":  0,
			"mac":         value(nic, "mac", ""),
			"switch_name": value(options, fmt.Sprintf("switch%d", index+1), ""),
		}
		if index == 0 {
			item["gateway"] = value(nic, "gateway", "")
			item["band_width"] = value(network, "bandwidth", 0)
			if truth(value(network, "is_nat", false)) {
				item["switch_name"] = value(options, "switch3", "vmbr2")
			}
		}
		if attachIP, ok := nic["attachip"]; ok {
			item["attachip"] = attachIP
		}
		if index == 0 {
			item["dns1"] = value(nic, "dns1", value(options, "dns1", ""))
			item["dns2"] = value(nic, "dns2", value(options, "dns2", ""))
		}
		if includeLimits {
			item["vlanid"] = value(network, fmt.Sprintf("vlanid%d", index+1), value(options, fmt.Sprintf("vlanid%d", index+1), 0))
			if index == 0 {
				item["inlimit"] = value(options, "bandwidth_in", 0)
			}
		}
		result = append(result, item)
	}
	return result
}

func windowsVHD(image string) string {
	image = strings.TrimSpace(image)
	if image == "" || strings.HasSuffix(strings.ToLower(image), ".vhdx") || strings.HasSuffix(strings.ToLower(image), ".vhd") {
		return image
	}
	return image + ".vhdx"
}

func requestedOS(instance master.Instance, op master.Operation) (string, string) {
	if op.Action == "create" || op.Action == "recreate" {
		return instance.OS, instance.OSType
	}
	return op.OS, op.OSType
}

func object(value any) map[string]any {
	result, _ := value.(map[string]any)
	if result == nil {
		return map[string]any{}
	}
	return result
}

func value(source map[string]any, key string, fallback any) any {
	if source == nil {
		return fallback
	}
	if result, ok := source[key]; ok && result != nil {
		return result
	}
	return fallback
}

func truth(value any) bool {
	switch item := value.(type) {
	case bool:
		return item
	case int:
		return item != 0
	case int64:
		return item != 0
	case float64:
		return item != 0
	case string:
		return item == "1" || strings.EqualFold(item, "true") || strings.EqualFold(item, "yes")
	default:
		return false
	}
}

func mustJSONString(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
