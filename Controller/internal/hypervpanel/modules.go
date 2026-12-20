package hypervpanel

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"openqz/controller/internal/hyperv"
	rt "openqz/controller/internal/runtime"
	"openqz/controller/sdk"
	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

//go:embed module_page.mjs
var modulePage []byte

//go:embed dashboard.mjs
var dashboardPage []byte

type capabilityModule struct {
	service    *hyperv.Service
	actions    map[string]string
	management *plugin
	section    string
	life       context.Context
	cancel     context.CancelFunc
	running    sync.Map
}

type moduleDefinition struct {
	pkg, name, contract, summary string
	functions                    []string
	actions                      map[string]string
}

var capabilityModules = []moduleDefinition{
	{pkg: "com.openqz.hyperv.lifecycle", name: "基础生命周期", contract: "lifecycle.v1", summary: "实例查询、状态、电源、配置与容量。", functions: []string{"listInstances", "getInstance", "updateInstance", "powerInstance", "reinstallInstance", "setGuestPassword", "getCapacity"}, actions: map[string]string{"listInstances": "list", "getInstance": "get", "updateInstance": "update", "powerInstance": "power", "reinstallInstance": "disk.reinstall", "setGuestPassword": "guest.password", "getCapacity": "capacity"}},
	{pkg: "com.openqz.hyperv.provisioning", name: "实例开通与删除", contract: "provisioning.v1", summary: "创建和删除操作由资源账本协调。", functions: []string{"createInstance", "deleteInstance", "listRecords"}, actions: map[string]string{"createInstance": "instance.create", "deleteInstance": "instance.delete", "listRecords": "instance.records"}},
	{pkg: "com.openqz.hyperv.network", name: "网络管理", contract: "network.v1", summary: "查看宿主机与虚拟交换机网络，并执行 Ping、TCP 连通性检测。", functions: []string{"getHost", "getHostNetwork", "ping", "tcpPing", "getNetwork", "applyNetwork", "setNetworkEnabled"}, actions: map[string]string{"getHost": "host", "getHostNetwork": "network.switches", "ping": "network.ping", "tcpPing": "network.tcp-ping", "getNetwork": "network.get", "applyNetwork": "network.apply", "setNetworkEnabled": "network.enabled"}},
	{pkg: "com.openqz.hyperv.storage", name: "存储管理", contract: "storage.v1", summary: "查看已配置存储池、磁盘和宿主机可用存储位置。", functions: []string{"listStoragePools", "discoverStorage", "listVolumes", "applyVolumes"}, actions: map[string]string{"listStoragePools": "storage.pools", "discoverStorage": "storage.discover", "listVolumes": "storage.list", "applyVolumes": "disk.edit"}},
	{pkg: "com.openqz.hyperv.snapshot", name: "快照管理", contract: "snapshot.v1", summary: "实例快照创建、还原与清理。", functions: []string{"listSnapshots", "createSnapshot", "restoreSnapshot", "deleteSnapshot"}, actions: map[string]string{"listSnapshots": "snapshot.list", "createSnapshot": "snapshot.create", "restoreSnapshot": "snapshot.restore", "deleteSnapshot": "snapshot.delete"}},
	{pkg: "com.openqz.hyperv.backup", name: "备份管理", contract: "backup.v1", summary: "备份创建、校验、还原与清理。", functions: []string{"listBackups", "createBackup", "verifyBackup", "restoreBackup", "deleteBackup"}, actions: map[string]string{"listBackups": "backup.list", "createBackup": "backup.create", "verifyBackup": "backup.verify", "restoreBackup": "backup.restore", "deleteBackup": "backup.delete"}},
	{pkg: "com.openqz.hyperv.port-mapping", name: "端口映射", contract: "port-mapping.v1", summary: "通过已配置的 iKuai 管理端口映射，并可为单条映射切换 GuestService 转发。", functions: []string{"listMappings", "applyMapping", "deleteMapping", "enableGuestForward", "restoreIkuaiForward"}, actions: map[string]string{"listMappings": "nat.list", "applyMapping": "nat.create", "deleteMapping": "nat.delete", "enableGuestForward": "nat.rescue", "restoreIkuaiForward": "nat.normal"}},
	{pkg: "com.openqz.hyperv.media", name: "镜像与启动介质", contract: "media.v1", summary: "查看镜像目录、挂载介质和调整启动顺序。", functions: []string{"listMedia", "setMountedMedia", "setBootOrder"}, actions: map[string]string{"listMedia": "media.list", "setMountedMedia": "dvd", "setBootOrder": "boot"}},
	{pkg: "com.openqz.hyperv.web-site", name: "Web 建站", summary: "通过 GuestService 转发来宾网站和 TCP 服务到母机。", functions: []string{"listWebForwards", "createWebForward", "updateWebForward", "deleteWebForward"}, actions: map[string]string{"listWebForwards": "web.list", "createWebForward": "web.create", "updateWebForward": "web.update", "deleteWebForward": "web.delete"}},
	{pkg: "com.openqz.hyperv.guestagent", name: "GuestAgent", summary: "来宾服务连接、环境和 Agent 信息。", functions: []string{"getGuestStatus"}, actions: map[string]string{"getGuestStatus": "guest.status"}},
}

func RegisterCapabilityModules(m *rt.Manager, service *hyperv.Service) error {
	return registerCapabilityModules(m, service, nil)
}

func RegisterPVE(m *rt.Manager, s *hyperv.Service, path, home string) error {
	life, cancel := context.WithCancel(context.Background())
	mod := &capabilityModule{section: "pve", management: &plugin{service: s, path: path, routerPath: filepath.Join(home, "ikuai-settings.json"), passwordPath: filepath.Join(home, "ikuai-password")}, service: s, actions: map[string]string{"host": "host", "capacity": "capacity", "list": "list"}, life: life, cancel: cancel}
	manifest := sdk.Manifest{Package: "com.openqz.pve", Name: "Proxmox VE", Version: "1.0.0", Author: "OpenQZ", Description: "PVE 宿主机管理", Types: []string{"plugin"},
		Functions: []sdk.Function{{Name: "host"}, {Name: "capacity"}, {Name: "list"}},
		WebPages:  []sdk.WebPage{{ID: "overview", Title: "宿主机管理", Entry: "page.mjs", Module: "./Overview", Calls: []string{"host", "capacity", "list"}}},
		Sidebar:   []sdk.SidebarEntry{{Page: "overview", Label: "宿主机管理"}}}
	for _, w := range []sdk.WebPage{
		{ID: "settings", Title: "宿主机设置", Entry: "host-settings.mjs", Module: "./Settings", Calls: []string{"readPageSettings", "savePageSection", "capacity", "listMedia", "listMediaMeta", "saveMediaMeta", "testRouter"}},
		{ID: "shell", Title: "宿主机 Shell", Entry: "terminal.mjs", Module: "./Bash", Calls: []string{"hostShellStart", "hostShellWrite", "hostShellResize", "hostShellRead", "hostShellClose"}},
		{ID: "guest-shell", Title: "Guest 终端", Entry: "terminal.mjs", Module: "./GuestShell", Calls: []string{"list", "guestShell"}},
	} {
		manifest.WebPages = append(manifest.WebPages, w)
		manifest.Sidebar = append(manifest.Sidebar, sdk.SidebarEntry{Page: w.ID, Label: w.Title})
		for _, n := range w.Calls {
			if _, exists := mod.actions[n]; !exists {
				manifest.Functions = append(manifest.Functions, sdk.Function{Name: n})
			}
		}
	}
	if err := m.RegisterBuiltin(manifest, map[string][]byte{
		"terminal.mjs":      terminalPage,
		"page.mjs":          []byte(strings.ReplaceAll(string(page), "Hyper-V", "Proxmox VE")),
		"host-settings.mjs": []byte("const pveMode = true;\n" + strings.ReplaceAll(string(dashboardPage), "__SECTION__", `"host"`)),
	}, mod); err != nil {
		cancel()
		return err
	}
	web := sdk.Manifest{Package: "com.openqz.pve.web-proxy", Name: "PVE Web 管理", Version: "1.0.0", Author: "OpenQZ", Description: "通过主控中继访问本机 Proxmox VE 管理界面。", Types: []string{"plugin"},
		WebPages: []sdk.WebPage{{ID: "manage", Title: "PVE Web 管理", Entry: "proxy.mjs", Module: "./PVEWeb"}},
		Sidebar:  []sdk.SidebarEntry{{Page: "manage", Label: "PVE Web 管理"}}}
	// Current panels mount the isolated integration directly, outside the
	// plugin RPC bridge. Give older panel builds a clear compatibility error.
	fallback := []byte(`export function init(){} export async function get(){return ()=>({mount(root){root.textContent='请更新主控面板后再打开 PVE Web 管理。'}})}`)
	if err := m.RegisterBuiltin(web, map[string][]byte{"proxy.mjs": fallback}, &capabilityModule{section: "web-proxy"}); err != nil {
		return err
	}
	return registerCapabilityModules(m, s, nil)
}
func registerCapabilityModules(m *rt.Manager, service *hyperv.Service, management *plugin) error {
	for _, module := range capabilityModules {
		section := strings.TrimPrefix(module.pkg, "com.openqz.hyperv.")
		isPVE := service != nil && service.Config.VSOCK != nil
		if isPVE {
			module.pkg = "com.openqz.pve." + section
		}
		custom := true
		actions := make(map[string]string, len(module.actions)+3)
		for name, action := range module.actions {
			actions[name] = action
		}
		names := append([]string{}, module.functions...)
		if isPVE {
			names = append(names, "settings")
			if section == "network" && service.NetworkPolicyPath != "" {
				names = append(names, "saveSettings")
			}
		}
		if custom {
			if _, exists := actions["listInstances"]; !exists {
				actions["listInstances"] = "list"
				names = append(names, "listInstances")
			}
			names = append(names, "pageQuery", "startOperation", "operationStatus")
		}
		if section == "provisioning" {
			actions["listMedia"] = "media.list"
			names = append(names, "listMedia")
		}
		if section == "network" {
			actions["getHostAddresses"] = "network.host"
			names = append(names, "getHostAddresses")
		}
		if section == "storage" && !isPVE {
			actions["listInstances"] = "storage.inventory"
		}
		if section == "port-mapping" {
			actions["getForwardingInfo"] = "nat.inventory"
			names = append(names, "getForwardingInfo")
		}
		if section == "media" && management != nil {
			names = append(names, "listMediaMeta", "saveMediaMeta")
		}
		if custom && management != nil {
			names = append(names, "settings", "saveSettings", "testRouter")
		}
		functions := make([]sdk.Function, 0, len(names))
		for _, name := range names {
			functions = append(functions, sdk.Function{Name: name})
		}
		manifest := sdk.Manifest{
			Package: module.pkg, Name: module.name, Version: "1.0.0", Author: "OpenQZ",
			Description: module.summary, Types: []string{"plugin"}, Functions: functions,
			WebPages: []sdk.WebPage{{ID: "manage", Title: module.name, Entry: "module.mjs", Module: "./Overview", Calls: names}},
			Sidebar:  []sdk.SidebarEntry{{Page: "manage", Label: module.name}},
		}
		if custom && (!isPVE || section == "network" && service.NetworkPolicyPath != "") {
			manifest.WebPages = append(manifest.WebPages, sdk.WebPage{ID: "settings", Title: module.name + "设置", Entry: "module.mjs", Module: "./Settings", Calls: names})
		}
		if custom && section != "guestagent" {
			manifest.WebPages = append(manifest.WebPages, sdk.WebPage{ID: "actions", Title: module.name + "操作", Entry: "module.mjs", Module: "./Actions", Calls: names})
		}
		if section == "port-mapping" {
			manifest.WebPages = append(manifest.WebPages, sdk.WebPage{ID: "router", Title: "iKuai 管理", Entry: "module.mjs", Module: "./Router"})
		}
		if module.contract != "" {
			manifest.Types = append(manifest.Types, module.contract)
		}
		pageSource := strings.Replace(string(modulePage), "__MODULE_FUNCTIONS__", mustJSON(module.functions), 1)
		pageSource = strings.Replace(pageSource, "__MODULE_SUMMARY__", mustJSON(module.summary), 1)
		pageSource = strings.Replace(pageSource, "__MODULE_NAME__", mustJSON(module.name), 1)
		page := []byte(pageSource)
		if custom {
			page = []byte(strings.ReplaceAll(string(dashboardPage), "__SECTION__", mustJSON(section)))
		}
		if isPVE {
			page = append([]byte("const pveMode = true;\n"), page...)
		}
		life, cancel := context.WithCancel(context.Background())
		if err := m.RegisterBuiltin(manifest, map[string][]byte{"module.mjs": page}, &capabilityModule{service: service, actions: actions, management: management, section: section, life: life, cancel: cancel}); err != nil {
			cancel()
			return fmt.Errorf("register %s: %w", module.pkg, err)
		}
	}
	return nil
}

func (p *capabilityModule) HTTP(context.Context, sdk.Request) (sdk.Response, error) {
	return sdk.Response{Status: 404}, nil
}
func (p *capabilityModule) Close() error {
	if p.cancel != nil {
		p.cancel()
	}
	if p.section == "pve" {
		return p.management.Close()
	}
	return nil
}
func (p *capabilityModule) Wait() error { return nil }
func (p *capabilityModule) Call(ctx context.Context, name string, body json.RawMessage) (json.RawMessage, error) {
	if p.section == "pve" {
		switch name {
		case "readPageSettings":
			return p.management.readPVESettings()
		case "savePageSection":
			return p.management.savePVESection(ctx, body)
		case "listMedia", "listMediaMeta", "saveMediaMeta", "testRouter":
			return p.management.Call(ctx, name, body)
		}
		if strings.HasPrefix(name, "hostShell") {
			return p.management.Call(ctx, name, body)
		}
		if name == "guestShell" {
			var input struct {
				InstanceID hostv1.ID `json:"instanceId"`
				hyperv.TerminalInput
			}
			rawInput, err := convertPageJSON(body, false)
			if err != nil || json.Unmarshal(rawInput, &input) != nil || input.InstanceID <= 0 {
				return nil, domain.ErrTerminalInput
			}
			input.Owner = "openqz-pve-panel"
			raw, err := json.Marshal(input.TerminalInput)
			if err != nil {
				return nil, err
			}
			return p.service.Execute(ctx, hyperv.Request{Action: "guest.terminal", InstanceID: input.InstanceID, Params: raw})
		}
		if _, ok := p.actions[name]; !ok {
			return nil, domain.UnsupportedOperation(name)
		}
	}
	if name == "settings" && p.service != nil && p.service.Config.VSOCK != nil {
		config := p.service.HostConfig()
		return pageJSON(marshalJSON(map[string]any{"platform": "pve", "snapshotConsistency": "standard", "backupRoot": config.BackupRoot, "storagePools": config.StoragePools, "networks": config.Networks}))
	}
	if name == "saveSettings" && p.section == "network" && p.service != nil && p.service.NetworkPolicyPath != "" {
		return savePVENetworks(p.service, body)
	}
	if name == "pageQuery" || name == "startOperation" || name == "operationStatus" {
		return p.pageOperation(ctx, name, body)
	}
	if p.management != nil {
		switch name {
		case "settings":
			raw, err := p.management.Call(ctx, name, body)
			if err != nil {
				return nil, err
			}
			return pageJSON(raw)
		case "testRouter", "listMediaMeta", "saveMediaMeta":
			return p.management.Call(ctx, name, body)
		case "saveSettings":
			values, err := convertPageJSON(body, false)
			if err != nil {
				return nil, err
			}
			input, err := json.Marshal(map[string]any{"section": p.section, "values": values})
			if err != nil {
				return nil, err
			}
			return p.management.Call(ctx, "saveSection", input)
		}
	}
	action, supported := p.actions[name]
	if !supported {
		return nil, errors.New(name + " is not implemented by this controller")
	}
	var input struct {
		InstanceID int64           `json:"instanceId"`
		TaskID     int64           `json:"taskId"`
		VMID       string          `json:"vmId"`
		Params     json.RawMessage `json:"params"`
	}
	if len(body) == 0 || string(body) == "null" {
		body = json.RawMessage("{}")
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return nil, err
	}
	params := json.RawMessage("{}")
	if len(input.Params) > 0 {
		params = input.Params
	} else {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(body, &values); err != nil {
			return nil, err
		}
		delete(values, "instanceId")
		delete(values, "taskId")
		delete(values, "vmId")
		delete(values, "params")
		delete(values, "action")
		params, _ = json.Marshal(values)
	}
	result, err := p.service.Execute(ctx, hyperv.Request{Action: action, InstanceID: hostv1.ID(input.InstanceID), TaskID: hostv1.ID(input.TaskID), VMID: input.VMID, Params: params})
	if err == nil && p.section == "pve" && action == "list" {
		return pageJSON(result)
	}
	return result, err
}

func mustJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
