package qz

import (
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"

	"openqz/internal/master"
)

func number(input any) *float64 {
	var result float64
	switch v := input.(type) {
	case float64:
		result = v
	case string:
		var err error
		result, err = strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return nil
		}
	default:
		return nil
	}
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil
	}
	return &result
}
func (c *Client) MonitorNode(ctx context.Context, node master.Node) (master.NodeMonitor, error) {
	paths := map[string]string{"kvm": "/api/v1/vhost/getCompanyInfo", "hyperv": "/api/qzcloud/GetCompanyInfo"}
	path, ok := paths[node.Type]
	if !ok || node.APIKey == "" {
		return master.NodeMonitor{}, errors.New("invalid QZ node configuration")
	}
	reply, err := c.post(ctx, node, path, []any{}, "")
	if err != nil {
		return master.NodeMonitor{}, err
	}
	data, ok := reply["data"].(map[string]any)
	if !ok {
		return master.NodeMonitor{}, errors.New("invalid node monitor response")
	}
	result := master.NodeMonitor{CPUUsage: number(data["cpuUsage"]), Memory: number(data["memory"]), FreeMemory: number(data["freeMemory"]), Space: []master.NodeDiskMonitor{}}
	result.MemoryUnit = "GB"
	if node.Type == "kvm" {
		result.MemoryUnit = "MB"
	}
	if ksm, ok := data["ksm"].(string); ok {
		result.KSM = ksm
	} else if ksm := number(data["ksm"]); ksm != nil {
		result.KSM = *ksm
	}
	if result.Memory != nil && result.FreeMemory != nil && *result.Memory > 0 {
		usage := math.Round(((*result.Memory-*result.FreeMemory) / *result.Memory)*10000) / 100
		result.MemUsage = &usage
	}
	if disks, ok := data["space"].([]any); ok {
		for _, disk := range disks {
			item, ok := disk.(map[string]any)
			if !ok {
				continue
			}
			name, _ := item["name"].(string)
			result.Space = append(result.Space, master.NodeDiskMonitor{Name: name, Size: number(item["size"]), FreeSpace: number(item["freeSpace"])})
		}
	}
	return result, nil
}
func (c *Client) MonitorNodeNetwork(ctx context.Context, node master.Node) (master.NodeNetworkMonitor, error) {
	result := master.NodeNetworkMonitor{Items: []master.NodeNetworkItem{}}
	if node.Type == "kvm" {
		return result, nil
	}
	if node.Type != "hyperv" || node.APIKey == "" {
		return result, errors.New("invalid QZ node configuration")
	}
	reply, err := c.post(ctx, node, "/api/qzcloud/GetNetworkMonitoring", []any{}, "")
	if err != nil {
		return result, err
	}
	data, ok := reply["data"].(map[string]any)
	if !ok {
		empty, emptyArray := reply["data"].([]any)
		if !emptyArray || len(empty) != 0 {
			return result, errors.New("invalid node network monitor response")
		}
		data = map[string]any{}
	}
	for name, raw := range data {
		values, ok := raw.([]any)
		if !ok || len(values) < 2 {
			return result, errors.New("invalid node network monitor item")
		}
		result.Items = append(result.Items, master.NodeNetworkItem{InstanceName: name, OutboundKBps: number(values[0]), InboundKBps: number(values[1])})
	}
	sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].InstanceName < result.Items[j].InstanceName })
	result.Supported = true
	return result, nil
}
