package master

import (
	"context"
	"errors"
)

type NodeDiskMonitor struct {
	Name      string   `json:"name"`
	Size      *float64 `json:"size"`
	FreeSpace *float64 `json:"freeSpace"`
}
type NodeMonitor struct {
	CPUUsage   *float64          `json:"cpuUsage"`
	Memory     *float64          `json:"memory"`
	FreeMemory *float64          `json:"freeMemory"`
	MemoryUnit string            `json:"memoryUnit"`
	MemUsage   *float64          `json:"memUsage"`
	KSM        any               `json:"ksm"`
	Space      []NodeDiskMonitor `json:"space"`
}
type NodeNetworkItem struct {
	InstanceName string   `json:"instanceName"`
	OutboundKBps *float64 `json:"outboundKBps"`
	InboundKBps  *float64 `json:"inboundKBps"`
}
type NodeNetworkMonitor struct {
	Supported bool              `json:"supported"`
	Items     []NodeNetworkItem `json:"items"`
}
type NodeMonitorClient interface {
	MonitorNode(context.Context, Node) (NodeMonitor, error)
	MonitorNodeNetwork(context.Context, Node) (NodeNetworkMonitor, error)
}

func (s *Service) MonitorNode(ctx context.Context, id string) (NodeMonitor, error) {
	node, err := s.repo.Node(ctx, id)
	if err != nil {
		return NodeMonitor{}, err
	}
	client, ok := s.node.(NodeMonitorClient)
	if !ok {
		return NodeMonitor{}, errors.New("node monitoring unavailable")
	}
	return client.MonitorNode(ctx, node)
}
func (s *Service) MonitorNodeNetwork(ctx context.Context, id string) (NodeNetworkMonitor, error) {
	node, err := s.repo.Node(ctx, id)
	if err != nil {
		return NodeNetworkMonitor{}, err
	}
	client, ok := s.node.(NodeMonitorClient)
	if !ok {
		return NodeNetworkMonitor{}, errors.New("node monitoring unavailable")
	}
	return client.MonitorNodeNetwork(ctx, node)
}
