package hypervpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/pve"
)

func (p *plugin) readPVESettings() (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, err := pve.Load(p.path)
	if err != nil {
		return nil, fmt.Errorf("读取 PVE 宿主机配置失败: %w", err)
	}
	router, pass, err := p.readRouter()
	if err != nil {
		return nil, err
	}
	var stores []pve.DirectoryStore
	if driver, ok := p.service.Platform.(*pve.Provider); ok {
		stores = driver.DirectoryStores()
	}
	return pageJSON(marshalJSON(map[string]any{
		"storagePools": p.service.HostConfig().StoragePools, "stores": stores, "router": router, "hasPassword": pass != "",
		"templateRoots": c.TemplateRoots(), "snapshotVMState": c.SnapshotVMState,
		"platform": "pve", "instances": number(c.Limits.Instances), "cpu": number(c.Limits.CPU),
		"memoryBytes": number(c.Limits.MemoryBytes), "networks": p.service.NetworkCatalog(),
		"networkEditable": p.service.NetworkPolicyPath != "",
		"provision":       c.Provision, "iso": c.ISO, "backup": c.Backup, "forwarding": c.Forwarding,
	}))
}

func (p *plugin) savePVESection(ctx context.Context, body json.RawMessage) (json.RawMessage, error) {
	var patch struct {
		Section string          `json:"section"`
		Values  json.RawMessage `json:"values"`
	}
	if err := hyperv.Decode(bytes.NewReader(body), &patch); err != nil {
		return nil, err
	}
	if patch.Section == "network" {
		return savePVENetworks(p.service, patch.Values)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c, err := pve.Load(p.path)
	if err != nil {
		return nil, fmt.Errorf("读取 PVE 宿主机配置失败: %w", err)
	}
	decode := func(dst any) error { return hyperv.Decode(bytes.NewReader(patch.Values), dst) }
	var input settingsInput
	switch patch.Section {
	case "host":
		var fields struct{ Instances, CPU, MemoryBytes *string }
		if err := decode(&fields); err != nil {
			return nil, err
		}
		if fields.Instances == nil || fields.CPU == nil || fields.MemoryBytes == nil {
			return nil, errors.New("请提交全部三项资源限额，留空使用默认值")
		}
		c.Limits, err = parseLimits(*fields.Instances, *fields.CPU, *fields.MemoryBytes)
		if err != nil {
			return nil, err
		}
	case "storage":
		var v struct {
			StoragePools []hyperv.StoragePool
			First, Last  int
			CPUModel     string
		}
		raw, err := convertPageJSON(patch.Values, false)
		if err != nil {
			return nil, err
		}
		if err := hyperv.Decode(bytes.NewReader(raw), &v); err != nil {
			return nil, err
		}
		if v.StoragePools == nil {
			return nil, errors.New("缺少存储池配置")
		}
		c.StoragePools = v.StoragePools
		if v.First != 0 || v.Last != 0 || v.CPUModel != "" || c.Provision != nil {
			if v.First < 100 || v.Last < v.First || v.Last > 999999999 || v.Last-v.First > 100000 {
				return nil, errors.New("VMID 须为 100 到 999999999，结束值不能小于起始值，跨度不能超过 100000")
			}
			roots := c.TemplateRoots()
			if len(roots) == 0 {
				return nil, errors.New("请先在 ISO 与系统模板中设置 QCOW2 模板目录")
			}
			c.Provision = &pve.Provisioning{First: v.First, Last: v.Last, CPUModel: v.CPUModel, Templates: roots[0]}
			c.ExtraTemplates = roots[1:]
		}
		driver, ok := p.service.Platform.(*pve.Provider)
		if !ok {
			return nil, errors.New("PVE 服务不可用")
		}
		if err := driver.NormalizeStorage(&c); err != nil {
			return nil, err
		}
	case "media":
		var v struct {
			TemplateRoots []string
			ISO           map[string]string
		}
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.TemplateRoots == nil || v.ISO == nil {
			return nil, errors.New("缺少模板或 ISO 目录设置")
		}
		if c.Provision != nil {
			if len(v.TemplateRoots) == 0 {
				return nil, errors.New("已启用开通，请保留至少一个 QCOW2 模板目录")
			}
			c.Provision.Templates, v.TemplateRoots = v.TemplateRoots[0], v.TemplateRoots[1:]
		}
		c.ExtraTemplates, c.ISO = v.TemplateRoots, v.ISO
	case "snapshot":
		var v struct{ SnapshotVMState *bool }
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.SnapshotVMState == nil {
			return nil, errors.New("缺少快照设置")
		}
		c.SnapshotVMState = *v.SnapshotVMState
	case "port-mapping":
		var v struct {
			pve.Forwarding
			Router         routerSettings `json:"router"`
			RouterPassword string         `json:"routerPassword"`
		}
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.Router.URL == "" || v.Router.Username == "" {
			return nil, errors.New("请填写 iKuai 地址和账号")
		}
		if v.ForwardPortStart == 0 || v.VsockPortStart == 0 || v.ForwardPortEnd < v.ForwardPortStart || v.VsockPortEnd < v.VsockPortStart || v.ForwardPortEnd-v.ForwardPortStart != v.VsockPortEnd-v.VsockPortStart {
			return nil, errors.New("映射和灾备端口范围必须有效且数量相同")
		}
		if c.Forwarding != nil && c.Forwarding.Bridge != v.Bridge {
			return nil, errors.New("已绑定 NAT 网桥，不能在线更换网桥")
		}
		c.Forwarding = &v.Forwarding
		input.Router, input.RouterPassword = v.Router, v.RouterPassword
	default:
		return nil, errors.New("未知的 PVE 宿主机设置分组")
	}
	err = p.service.ApplyHostSettings(ctx, func(conf *hyperv.Config, router *hyperv.Router) error {
		if patch.Section == "host" {
			conf.Limits = c.Limits
			return writeJSON(p.path, c)
		}
		driver, ok := p.service.Platform.(*pve.Provider)
		if !ok {
			return errors.New("PVE 服务不可用")
		}
		return driver.ApplySettings(ctx, c, conf, func() error {
			if patch.Section != "port-mapping" {
				return writeJSON(p.path, c)
			}
			if err := p.service.CheckPortPairs(ctx, *conf); err != nil {
				return err
			}
			active, _, err := p.persistWithRouter(input, c)
			if err != nil {
				return err
			}
			*router = active
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("保存 PVE 宿主机设置失败: %w", err)
	}
	return json.RawMessage(`{"ok":true,"applied":true}`), nil
}

func savePVENetworks(s *hyperv.Service, body json.RawMessage) (json.RawMessage, error) {
	if s.NetworkPolicyPath == "" {
		return nil, errors.New("此节点未启用线路策略保存")
	}
	var v struct {
		Networks []hyperv.HostNetwork `json:"networks"`
	}
	raw, err := convertPageJSON(body, false)
	if err != nil {
		return nil, err
	}
	if err = hyperv.Decode(bytes.NewReader(raw), &v); err != nil {
		return nil, err
	}
	err = s.SetNetworkPolicies(v.Networks, func(rows []hyperv.HostNetwork) error { return writeJSON(s.NetworkPolicyPath, rows) })
	return json.RawMessage(`{}`), err
}
