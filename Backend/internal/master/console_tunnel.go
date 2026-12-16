package master

import (
	"context"
	"fmt"
	"strings"
)

type ConsoleTunnelTarget struct {
	HostID     int64
	InstanceID int64
	VMID       string
}

func remotePlatform(platform string) string {
	switch strings.ToLower(platform) {
	case "hyperv":
		return "vmconnect"
	case "pve", "kvm":
		return "vnc"
	}
	return ""
}

type RemoteTarget struct {
	Host, Instance            int64
	Name, VM, Protocol, Owner string
}

// A newly provisioned machine may only have the controller's immutable
// instance ID. Resolve it through the enrolled host, then pin it in the grant.
func (s *Service) RemoteTarget(ctx context.Context, p Principal, id, kind string) (RemoteTarget, error) {
	var t RemoteTarget
	admin := p.Kind == "admin" || p.Kind == AdminEmbedPrincipal
	if admin {
		if _, err := requireRBACPermission(ctx, s.repo, p.ID, "instances.write"); err != nil {
			return t, err
		}
	}
	i, err := s.Get(ctx, p, id)
	if err != nil {
		return t, err
	}
	if i.BusyTask != "" || (!admin && i.ExpiryStatus != "") {
		return t, s.instanceOperationConflict(ctx, i)
	}
	if !admin && i.ExpiresAt != nil && !i.ExpiresAt.After(s.Now()) {
		return t, expiredOperation("远程连接", *i.ExpiresAt)
	}
	if i.State != "running" {
		return t, notRunning("远程连接", i.State)
	}
	if !admin && i.NetworkDisabled {
		return t, conflict("NETWORK_DISABLED", "远程连接受限：实例网络已停用，请联系管理员恢复网络。")
	}
	n, err := s.repo.Node(ctx, i.NodeID)
	if err != nil {
		return t, err
	}
	h, b, err := ControllerIDs(n, i)
	if err != nil {
		return t, err
	}
	protocol := remotePlatform(n.Type)
	if h <= 0 || b <= 0 || i.Name == "" || protocol == "" {
		return t, fmt.Errorf("%w: 请先核对实例与新控制器的虚拟机绑定", ErrConflict)
	}
	switch kind {
	case "console":
	case "desktop":
		protocol = "ssh"
		if strings.EqualFold(i.OSType, "windows") {
			protocol = "rdp"
		}
	default:
		return t, ErrInvalid
	}
	if i.ControllerVMID == "" {
		client, ok := s.node.(controllerIdentityClient)
		if !ok || i.ControllerHostID != h || i.ControllerInstanceID != b {
			return t, conflict("CONTROLLER_BINDING_INVALID", "远程连接受限：无法核实虚拟机身份，请联系管理员核对控制器绑定。")
		}
		name, guid, e := client.ControllerIdentity(ctx, h, b)
		if e != nil {
			return t, e
		}
		if name != i.Name || guid == "" {
			return t, fmt.Errorf("%w: 虚拟机绑定不匹配", ErrConflict)
		}
		i.ControllerVMID = guid
	}
	return RemoteTarget{h, b, i.Name, i.ControllerVMID, protocol, i.CustomerID}, nil
}

// ConsoleTunnelTarget resolves the enrolled Hyper-V identity after applying
// the caller's normal instance access rules.
func (s *Service) ConsoleTunnelTarget(ctx context.Context, principal Principal, id string) (ConsoleTunnelTarget, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return ConsoleTunnelTarget{}, err
	}
	switch instance.State {
	case "creating", "provisioning", "reinstalling", "reinstall_failed", "failed", "deleting":
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 实例当前状态为%s，无法打开控制台", ErrConflict, instanceStateName(instance.State))
	}

	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return ConsoleTunnelTarget{}, err
	}
	if !strings.EqualFold(node.Type, "hyperv") {
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 当前控制台通道仅支持 Hyper-V", ErrInvalid)
	}
	hostID, controllerInstanceID, err := ControllerIDs(node, instance)
	if err != nil {
		return ConsoleTunnelTarget{}, err
	}
	if hostID <= 0 || controllerInstanceID <= 0 {
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 实例尚未绑定新控制器", ErrConflict)
	}
	client, ok := s.node.(controllerIdentityClient)
	if !ok {
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 新控制器身份接口未启用", ErrConflict)
	}
	name, vmID, err := client.ControllerIdentity(ctx, hostID, controllerInstanceID)
	if err != nil {
		return ConsoleTunnelTarget{}, err
	}
	if name != instance.Name || strings.TrimSpace(vmID) == "" {
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 宿主机虚拟机名称与当前实例不匹配", ErrConflict)
	}
	if instance.ControllerVMID != "" && !strings.EqualFold(instance.ControllerVMID, vmID) {
		return ConsoleTunnelTarget{}, fmt.Errorf("%w: 虚拟机原生标识发生变化", ErrConflict)
	}
	return ConsoleTunnelTarget{HostID: hostID, InstanceID: controllerInstanceID, VMID: vmID}, nil
}
