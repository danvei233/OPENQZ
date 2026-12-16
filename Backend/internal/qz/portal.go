package qz

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"openqz/internal/master"
)

// PortalOperation calls the instance-level QZ APIs used by the user console.
func (c *Client) PortalOperation(ctx context.Context, node master.Node, instance master.Instance, action string, input map[string]any) (map[string]any, error) {
	if node.APIKey == "" {
		return nil, notSent("QZ node API key is empty", "未配置节点密钥")
	}
	if node.Type != "kvm" && node.Type != "hyperv" {
		return nil, notSent("unsupported QZ node type", "节点类型不支持")
	}
	nameKey := "host_name"
	if node.Type == "hyperv" {
		nameKey = "vm_name"
	}
	body := map[string]any{nameKey: instance.Name}
	var path, password string
	switch action {
	case "thumbnail":
		body["width"], body["height"] = 400, 260
		path = "/api/v1/vhost/thumbnailHost"
		if node.Type == "hyperv" {
			path = "/api/qzcloud/GetThumbnailImageHyperV"
		}
	case "history-cpu", "history-memory", "history-network":
		if node.Type != "hyperv" {
			return historyResult(false, nil), nil
		}
		path = map[string]string{
			"history-cpu":     "/api/qzcloud/GetCpuHistory",
			"history-memory":  "/api/qzcloud/GetMemHistory",
			"history-network": "/api/qzcloud/GetNetworkHistory",
		}[action]
	case "monitor":
		if node.Type == "kvm" {
			path = "/api/v1/vhost/realMonitorVirtual"
			body["network_name"] = instance.Name
		} else {
			path = "/api/qzcloud/MonitorHyperV"
		}
	case "password":
		password, _ = input["password"].(string)
		if len(password) < 8 || len(password) > 128 || strings.ContainsAny(password, "\x00\r\n") {
			return nil, master.ErrInvalid
		}
		if node.Type == "kvm" {
			path = "/api/v1/vhost/updatePawsswdVirtual"
			osType := strings.ToLower(instance.OSType)
			switch osType {
			case "ubuntu", "debian", "centos", "windows":
			default:
				return nil, notSent("unsupported QZ image OS type", "实例系统类型不支持密码修改")
			}
			username := "root"
			if osType == "windows" {
				username = "administrator"
			}
			body["passwd"], body["username"], body["os_type"] = password, username, osType
		} else {
			path = "/api/qzcloud/SetPasswordHyperV"
			body["password"] = password
		}
	case "sync-time":
		if node.Type != "hyperv" {
			return nil, notSent("time synchronization is unavailable for KVM", "节点不支持时间同步")
		}
		enabled, ok := input["enabled"].(bool)
		if !ok {
			return nil, master.ErrInvalid
		}
		path = "/api/qzcloud/SyncTimeHyperV"
		body["state"] = 2
		if enabled {
			body["state"] = 1
		}
	case "vnc":
		if node.Type == "kvm" {
			path = "/api/v1/vhost/getVncPasswd"
		} else {
			path = "/api/qzcloud/GetVmGuidHyperV"
		}
	case "iso-list":
		dir, _ := node.Options["iso_path"].(string)
		if dir == "" {
			return isoListResult(false, nil)
		}
		if node.Type == "kvm" {
			path, body = "/api/v1/get_isolist_kvm", map[string]any{"iso_path": dir}
		} else {
			path, body = "/api/qzcloud/GetISOList", map[string]any{"iso_dir": dir}
		}
	case "iso-mount":
		iso, ok := input["iso"].(string)
		if !ok || (iso != "" && !validISOName(iso)) {
			return nil, master.ErrInvalid
		}
		dir, _ := node.Options["iso_path"].(string)
		if iso != "" && dir == "" {
			return nil, notSent("node ISO directory is not configured", "未配置节点 ISO 目录")
		}
		isoPath := ""
		if iso != "" {
			separator := "/"
			if node.Type == "hyperv" {
				separator = `\`
			}
			isoPath = strings.TrimRight(dir, `/\`) + separator + iso
		}
		body["iso_path"] = isoPath
		if node.Type == "kvm" {
			path = "/api/v1/update_iso_kvm"
		} else {
			path = "/api/qzcloud/AttachISOHyperV"
		}
	case "boot-order":
		boot, _ := input["boot"].(string)
		if boot != "CD" && boot != "IDE" {
			return nil, master.ErrInvalid
		}
		if node.Type == "kvm" {
			path, body["boot"] = "/api/v1/boot_order", "idc"
			if boot == "CD" {
				body["boot"] = "iso"
			}
		} else {
			path, body["first"] = "/api/qzcloud/SetVmBootOrderHyperV", boot
		}
	default:
		return nil, master.ErrInvalid
	}
	response, err := c.post(ctx, node, path, body, password)
	history := strings.HasPrefix(action, "history-")
	if err != nil {
		var reply nodeError
		if (history || action == "iso-list") && errors.As(err, &reply) && reply.status == http.StatusNotFound && !reply.nodeCode {
			if history {
				return historyResult(false, nil), nil
			}
			return isoListResult(false, nil)
		}
		return nil, err
	}
	if action == "iso-list" {
		return isoListResult(true, response["data"])
	}
	if history {
		if response["data"] == nil {
			return historyResult(true, nil), nil
		}
		if list, ok := response["data"].([]any); ok {
			return historyResult(true, list), nil
		}
		return nil, errors.New("node returned an invalid list")
	}
	result, _ := response["data"].(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	if action == "vnc" {
		return vncResult(node, instance, result, input)
	}
	return result, nil
}

// PortalVNCForGUID reuses an enrolled legacy Hyper-V console gateway after
// checking that it resolves the same native virtual machine.
func (c *Client) PortalVNCForGUID(ctx context.Context, node master.Node, instance master.Instance, guid string, input map[string]any) (map[string]any, error) {
	data, err := c.HyperVConsoleForGUID(ctx, node, instance, guid)
	if err != nil {
		return nil, err
	}
	return vncResult(node, instance, data, input)
}

// HyperVConsoleForGUID verifies a legacy node's VM identity.
func (c *Client) HyperVConsoleForGUID(ctx context.Context, node master.Node, instance master.Instance, guid string) (map[string]any, error) {
	if node.Type != "hyperv" || node.APIKey == "" || guid == "" {
		return nil, errors.New("未配置可用的 Hyper-V 控制台网关和虚拟机标识")
	}
	response, err := c.post(ctx, node, "/api/qzcloud/GetVmGuidHyperV", map[string]any{"vm_name": instance.Name}, "")
	if err != nil {
		return nil, err
	}
	data, _ := response["data"].(map[string]any)
	actual, _ := data["guid"].(string)
	if !strings.EqualFold(actual, guid) {
		return nil, errors.New("控制台网关返回的虚拟机 GUID 与新控制器绑定不一致")
	}
	return data, nil
}

func validISOName(name string) bool {
	return len(name) <= 255 && !strings.ContainsAny(name, `/\`+"\x00\r\n") && strings.HasSuffix(strings.ToLower(name), ".iso")
}

func isoListResult(supported bool, data any) (map[string]any, error) {
	items := make([]string, 0)
	add := func(name string) {
		if validISOName(name) {
			items = append(items, name)
		}
	}
	switch list := data.(type) {
	case nil:
	case []any:
		for _, entry := range list {
			if name, ok := entry.(string); ok {
				add(name)
			}
		}
	case map[string]any:
		for name := range list {
			add(name)
		}
	default:
		return nil, errors.New("node returned an invalid ISO list")
	}
	sort.Strings(items)
	return map[string]any{"items": items, "supported": supported}, nil
}

func historyResult(supported bool, samples []any) map[string]any {
	if samples == nil {
		samples = []any{}
	}
	return map[string]any{"items": samples, "supported": supported}
}
