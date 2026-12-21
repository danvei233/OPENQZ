package hypervpanel

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/ikuai"
	rt "openqz/controller/internal/runtime"
	"openqz/controller/sdk"
	host "openqz/controller/sdk/host/v1"
)

//go:embed page.mjs
var page []byte

//go:embed terminal.mjs
var terminalPage []byte

//go:embed argus.mjs
var argusPage []byte

type plugin struct {
	service      *hyperv.Service
	path         string
	routerPath   string
	passwordPath string
	shells       shellManager
	inventory    taskInventory
	mu           sync.Mutex
}

type routerSettings = ikuai.StoredConfig

type settings struct {
	MediaOwners         map[string]string    `json:"mediaOwners,omitempty"`
	BackupRoot          string               `json:"backupRoot"`
	SnapshotConsistency string               `json:"snapshotConsistency"`
	RescueIP            string               `json:"rescueIp"`
	NATInterface        string               `json:"natInterface"`
	ForwardPortStart    uint16               `json:"forwardPortStart"`
	ForwardPortEnd      uint16               `json:"forwardPortEnd"`
	VsockPortStart      uint16               `json:"vsockPortStart"`
	VsockPortEnd        uint16               `json:"vsockPortEnd"`
	VsockRemoteOnly     bool                 `json:"vsockRemoteOnly"`
	ForwardAddress      string               `json:"forwardAddress"`
	MediaRoots          []string             `json:"mediaRoots"`
	Instances           string               `json:"instances"`
	CPU                 string               `json:"cpu"`
	MemoryBytes         string               `json:"memoryBytes"`
	Networks            []hyperv.HostNetwork `json:"networks"`
	StoragePools        []hyperv.StoragePool `json:"storagePools"`
	Router              routerSettings       `json:"router"`
	HasPassword         bool                 `json:"hasPassword"`
}

type settingsInput struct {
	settings
	RouterPassword string `json:"routerPassword"`
}

func number(v *uint64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatUint(*v, 10)
}

func limit(s string) (*uint64, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	v, e := strconv.ParseUint(s, 10, 64)
	if e != nil {
		return nil, e
	}
	return &v, nil
}

func parseLimits(instances, cpu, memoryBytes string) (hyperv.Limits, error) {
	var limits hyperv.Limits
	var err error
	if limits.Instances, err = limit(instances); err != nil {
		return limits, errors.New("最大实例数必须是非负整数或留空")
	}
	if limits.CPU, err = limit(cpu); err != nil {
		return limits, errors.New("最大分配核心数必须是非负整数或留空")
	}
	if limits.MemoryBytes, err = limit(memoryBytes); err != nil {
		return limits, errors.New("最大分配内存超出范围或格式错误")
	}
	return limits, nil
}

func Register(m *rt.Manager, s *hyperv.Service, path string) error {
	return RegisterManaged(m, s, path, filepath.Join(filepath.Dir(path), "ikuai-settings.json"), filepath.Join(filepath.Dir(path), "ikuai-password"))
}

func RegisterManaged(m *rt.Manager, s *hyperv.Service, path, routerPath, passwordPath string) error {
	management := &plugin{service: s, path: path, routerPath: routerPath, passwordPath: passwordPath}
	manifest := sdk.Manifest{Package: "com.openqz.hyperv", Name: "Hyper-V", Version: "1.0.0", Author: "OpenQZ", Description: "Hyper-V 宿主机管理", Types: []string{"plugin"},
		Functions: []sdk.Function{{Name: "settings"}, {Name: "host"}, {Name: "capacity"}, {Name: "list"}, {Name: "save"}, {Name: "saveHost"}, {Name: "testRouter"}, {Name: "discover"}, {Name: "hostProcesses"}, {Name: "stopHostProcess"}, {Name: "hostShellStart"}, {Name: "hostShellWrite"}, {Name: "hostShellRead"}, {Name: "hostShellClose"}, {Name: "hostShellResize"}},
		WebPages: []sdk.WebPage{
			{ID: "overview", Title: "宿主机管理", Entry: "page.mjs", Module: "./Overview", Calls: []string{"host", "capacity", "list"}},
			{ID: "settings", Title: "宿主机设置", Entry: "host-settings.mjs", Module: "./Settings", Calls: []string{"settings", "save", "saveHost", "readPageSettings", "savePageSection", "testRouter", "discoverStorage", "listMedia", "listMediaMeta", "saveMediaMeta", "capacity"}},
			{ID: "shell", Title: "宿主机 Shell", Entry: "terminal.mjs", Module: "./Shell", Calls: []string{"hostShellStart", "hostShellWrite", "hostShellRead", "hostShellClose", "hostShellResize"}},
			{ID: "tasks", Title: "任务管理器", Entry: "argus.mjs", Module: "./Tasks", Calls: []string{"taskData", "stopHostProcess"}},
		},
		Sidebar: []sdk.SidebarEntry{
			{Page: "overview", Label: "宿主机管理"},
			{Page: "settings", Label: "宿主机设置"},
			{Page: "shell", Label: "宿主机 Shell"},
			{Page: "tasks", Label: "任务管理器"},
		},
	}
	manifest.Functions = append(manifest.Functions, sdk.Function{Name: "readPageSettings"}, sdk.Function{Name: "savePageSection"}, sdk.Function{Name: "discoverStorage"})
	manifest.Functions = append(manifest.Functions, sdk.Function{Name: "taskData"}, sdk.Function{Name: "listMedia"}, sdk.Function{Name: "listMediaMeta"}, sdk.Function{Name: "saveMediaMeta"})
	if err := m.RegisterBuiltin(manifest, map[string][]byte{"page.mjs": page, "terminal.mjs": terminalPage, "argus.mjs": argusPage, "host-settings.mjs": []byte(strings.ReplaceAll(string(dashboardPage), "__SECTION__", `"host"`))}, management); err != nil {
		return err
	}
	return registerCapabilityModules(m, s, management)
}

func (p *plugin) HTTP(context.Context, sdk.Request) (sdk.Response, error) {
	return sdk.Response{Status: 404}, nil
}
func (p *plugin) Close() error { p.shells.closeAll(); return nil }
func (p *plugin) Wait() error  { return nil }

func (p *plugin) readRouter() (routerSettings, string, error) {
	var config routerSettings
	data, err := os.ReadFile(p.routerPath)
	if errors.Is(err, os.ErrNotExist) {
		return config, "", nil
	}
	if err != nil {
		return config, "", err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return config, "", fmt.Errorf("读取 iKuai 设置: %w", err)
	}
	password, err := os.ReadFile(p.passwordPath)
	if errors.Is(err, os.ErrNotExist) {
		password = nil
		err = nil
	}
	return config, strings.TrimRight(string(password), "\r\n"), err
}

func (p *plugin) Call(ctx context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "listMediaMeta":
		files, err := p.service.MediaCandidates(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(files)
	case "saveMediaMeta":
		var edit hyperv.MediaMetaEdit
		if err := hyperv.Decode(bytes.NewReader(raw), &edit); err != nil {
			return nil, err
		}
		if err := p.service.UpdateMediaMeta(ctx, edit); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "listMedia":
		data, e := p.service.Execute(ctx, hyperv.Request{Action: "media.list", Params: json.RawMessage(`{}`)})
		if e != nil {
			return nil, e
		}
		return pageJSON(data)
	case "taskData":
		return p.readTasks(ctx, raw)
	case "readPageSettings":
		data, err := p.Call(ctx, "settings", nil)
		if err != nil {
			return nil, err
		}
		return pageJSON(data)
	case "savePageSection":
		data, err := convertPageJSON(raw, false)
		if err != nil {
			return nil, err
		}
		return p.Call(ctx, "saveSection", data)
	case "discoverStorage":
		return p.service.Execute(ctx, hyperv.Request{Action: "storage.discover", Params: raw})
	case "hostProcesses":
		return p.service.Platform.Execute(ctx, "host.process.list", nil)
	case "stopHostProcess":
		var input struct {
			ProcessID int    `json:"processId"`
			StartTime string `json:"startTime"`
		}
		if err := hyperv.Decode(bytes.NewReader(raw), &input); err != nil {
			return nil, err
		}
		if input.ProcessID <= 4 || input.StartTime == "" {
			return nil, errors.New("a process ID and observed start time are required")
		}
		return p.service.Platform.Execute(ctx, "host.process.stop", input)
	case "hostShellStart":
		id, err := p.shells.start()
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"sessionId": id})
	case "hostShellWrite":
		var input struct {
			SessionID string `json:"sessionId"`
			Input     string `json:"input"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		session, err := p.shells.lookup(input.SessionID)
		if err != nil {
			return nil, err
		}
		if err := session.write(input.Input); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "hostShellRead":
		var input struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		session, err := p.shells.lookup(input.SessionID)
		if err != nil {
			return nil, err
		}
		output, closed := session.read()
		return json.Marshal(map[string]any{"output": output, "closed": closed})
	case "hostShellResize":
		var in struct {
			SessionID  string
			Cols, Rows int
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		s, err := p.shells.lookup(in.SessionID)
		if err != nil {
			return nil, err
		}
		if in.Cols < 2 || in.Rows < 2 || in.Cols > 1000 || in.Rows > 500 {
			return nil, errors.New("invalid terminal size")
		}
		if err = s.console.Resize(in.Cols, in.Rows); err != nil {
			return nil, err
		}
		return json.RawMessage(`true`), nil
	case "hostShellClose":
		var input struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		p.shells.close(input.SessionID)
		return json.RawMessage(`{"ok":true}`), nil
	}
	if name == "saveHost" {
		raw, _ = json.Marshal(map[string]any{"section": "host", "values": raw})
		name = "saveSection"
	}
	if name == "settings" || name == "save" || name == "saveSection" {
		p.mu.Lock()
		defer p.mu.Unlock()
	}
	if name == "saveSection" {
		var patch struct {
			Section string                     `json:"section"`
			Values  map[string]json.RawMessage `json:"values"`
		}
		if err := json.Unmarshal(raw, &patch); err != nil {
			return nil, err
		}
		keys := map[string][]string{
			"network":      {"networks"},
			"storage":      {"storagePools"},
			"backup":       {"backupRoot"},
			"snapshot":     {"snapshotConsistency"},
			"host":         {"instances", "cpu", "memoryBytes"},
			"media":        {"mediaRoots"},
			"port-mapping": {"rescueIp", "natInterface", "forwardPortStart", "forwardPortEnd", "vsockPortStart", "vsockPortEnd", "vsockRemoteOnly", "forwardAddress", "router", "routerPassword"},
		}
		allowed, ok := keys[patch.Section]
		if !ok {
			return nil, errors.New("unknown settings section")
		}
		current, err := p.currentSettings()
		if err != nil {
			return nil, err
		}
		var values map[string]json.RawMessage
		_ = json.Unmarshal(current, &values)
		for key, value := range patch.Values {
			if !slices.Contains(allowed, key) {
				return nil, fmt.Errorf("field %s is outside settings section %s", key, patch.Section)
			}
			values[key] = value
		}
		raw, err = json.Marshal(values)
		if err != nil {
			return nil, err
		}
		name = "save"
	}
	switch name {
	case "host", "capacity", "list":
		return p.service.Execute(ctx, hyperv.Request{Action: name, Params: raw})
	case "discover":
		result := map[string]any{}
		switches, err := p.service.Execute(ctx, hyperv.Request{Action: "network.switches"})
		if err != nil {
			return nil, err
		}
		result["switches"] = switches
		locations, err := p.service.Execute(ctx, hyperv.Request{Action: "storage.pools"})
		if err != nil {
			return nil, err
		}
		result["storage"] = locations
		volumes, err := p.service.Execute(ctx, hyperv.Request{Action: "storage.discover"})
		if err != nil {
			return nil, err
		}
		result["volumes"] = volumes
		return json.Marshal(result)
	case "settings":
		return p.currentSettings()
	case "testRouter":
		input, err := decodeSettings(raw)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		saved, savedPassword, err := p.readRouter()
		if err != nil {
			return nil, err
		}
		_, password, err := p.prepareRouter(input, saved, savedPassword)
		if err != nil {
			return nil, err
		}
		client, err := ikuai.New(ikuai.Config{URL: input.Router.URL, Username: input.Router.Username, Password: password, TLSFingerprint: input.Router.TLSFingerprint})
		if err != nil {
			return nil, err
		}
		if err := client.TestConnection(ctx); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "save":
		input, err := decodeSettings(raw)
		if err != nil {
			return nil, err
		}
		config, err := hyperv.LoadConfig(p.path)
		if err != nil {
			return nil, err
		}
		previous := config
		if id := p.service.HostID(); id > 0 {
			config.HostID = id
		}
		config.BackupRoot = input.BackupRoot
		config.SnapshotConsistency = input.SnapshotConsistency
		config.RescueIP = input.RescueIP
		config.NATInterface = input.NATInterface
		config.ForwardPortStart = input.ForwardPortStart
		config.ForwardPortEnd = input.ForwardPortEnd
		config.VsockPortStart = input.VsockPortStart
		config.VsockPortEnd = input.VsockPortEnd
		config.VsockRemoteOnly = input.VsockRemoteOnly
		config.ForwardAddress = input.ForwardAddress
		config.MediaRoots = input.MediaRoots
		// Explicit IDs belong to their original paths. Removed catalog roots must
		// disappear from this config without rebinding historical ledger IDs.
		config.MediaIDs = make(map[string]host.ID, len(previous.MediaIDs))
		for path, id := range previous.MediaIDs {
			for _, root := range config.MediaRoots {
				rel, err := filepath.Rel(root, path)
				if err == nil && rel != "." && filepath.IsLocal(rel) {
					config.MediaIDs[path] = id
					break
				}
			}
		}
		config.MediaOwners = previous.MediaOwners // Legacy data only; sidecars are authoritative.
		config.Networks = input.Networks
		config.StoragePools = input.StoragePools
		if config.Limits, err = parseLimits(input.Instances, input.CPU, input.MemoryBytes); err != nil {
			return nil, err
		}
		if err := config.Validate(); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(previous.Networks, config.Networks) || !reflect.DeepEqual(previous.StoragePools, config.StoragePools) {
			if err := p.validateResourceChanges(ctx, config); err != nil {
				return nil, err
			}
		}
		activeRouter, changed, err := p.persistWithRouter(input, config)
		if err != nil {
			return nil, err
		}
		p.service.UpdateRuntimeConfig(config, activeRouter)
		response := map[string]any{"ok": true, "applied": true}
		if changed {
			response["routerApplied"] = true
		}
		return json.Marshal(response)
	default:
		return nil, errors.New("unknown Hyper-V panel function")
	}
}

func (p *plugin) persistWithRouter(input settingsInput, config any) (hyperv.Router, bool, error) {
	oldRouter, oldPassword, err := p.readRouter()
	if err != nil {
		return nil, false, err
	}
	newRouter, password, err := p.prepareRouter(input, oldRouter, oldPassword)
	if err != nil {
		return nil, false, err
	}
	var activeRouter hyperv.Router
	if newRouter.URL != "" {
		activeRouter, err = ikuai.New(ikuai.Config{URL: newRouter.URL, Username: newRouter.Username, Password: password, TLSFingerprint: newRouter.TLSFingerprint})
		if err != nil {
			return nil, false, err
		}
	}
	restoreRouter := func() {
		if oldRouter.URL == "" {
			_ = os.Remove(p.routerPath)
			_ = os.Remove(p.passwordPath)
			return
		}
		_ = writePrivate(p.passwordPath, []byte(oldPassword))
		_ = writeJSON(p.routerPath, oldRouter)
	}
	if newRouter.URL == "" {
		if err := removeIfPresent(p.routerPath); err != nil {
			return nil, false, err
		}
		if err := removeIfPresent(p.passwordPath); err != nil {
			restoreRouter()
			return nil, false, err
		}
	} else {
		if input.RouterPassword != "" || oldPassword == "" {
			if err := writePrivate(p.passwordPath, []byte(password)); err != nil {
				restoreRouter()
				return nil, false, err
			}
		}
		if err := writeJSON(p.routerPath, newRouter); err != nil {
			restoreRouter()
			return nil, false, err
		}
	}
	if err := writeJSON(p.path, config); err != nil {
		restoreRouter()
		return nil, false, err
	}
	return activeRouter, oldRouter != newRouter, nil
}

func (p *plugin) currentSettings() (json.RawMessage, error) {
	c, err := hyperv.LoadConfig(p.path)
	if err != nil {
		return nil, err
	}
	router, password, err := p.readRouter()
	if err != nil {
		return nil, err
	}
	return json.Marshal(settings{
		BackupRoot: c.BackupRoot, RescueIP: c.RescueIP, NATInterface: c.NATInterface,
		SnapshotConsistency: c.SnapshotConsistency,
		ForwardPortStart:    c.ForwardPortStart, ForwardPortEnd: c.ForwardPortEnd,
		VsockPortStart: c.VsockPortStart, VsockPortEnd: c.VsockPortEnd,
		VsockRemoteOnly: c.VsockRemoteOnly, ForwardAddress: c.ForwardAddress,
		MediaOwners: c.MediaOwners, MediaRoots: c.MediaRoots, Instances: number(c.Limits.Instances), CPU: number(c.Limits.CPU),
		MemoryBytes: number(c.Limits.MemoryBytes), Networks: c.Networks, StoragePools: c.StoragePools,
		Router: router, HasPassword: password != "",
	})
}

func decodeSettings(raw json.RawMessage) (settingsInput, error) {
	var value settingsInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	return value, nil
}

func (p *plugin) prepareRouter(input settingsInput, saved routerSettings, oldPassword string) (routerSettings, string, error) {
	config := input.Router
	if strings.TrimSpace(config.URL) == "" && config.Username == "" && config.TLSFingerprint == "" && input.RouterPassword == "" {
		return routerSettings{}, "", nil
	}
	password := input.RouterPassword
	if password == "" {
		if oldPassword != "" && config != saved {
			return routerSettings{}, "", errors.New("修改 iKuai 地址、账号或证书指纹后，请重新输入密码")
		}
		password = oldPassword
	}
	if password == "" {
		return routerSettings{}, "", errors.New("iKuai 密码必填")
	}
	if _, err := ikuai.New(ikuai.Config{URL: config.URL, Username: config.Username, Password: password, TLSFingerprint: config.TLSFingerprint}); err != nil {
		return routerSettings{}, "", err
	}
	return config, password, nil
}

func (p *plugin) validateResourceChanges(ctx context.Context, config hyperv.Config) error {
	if len(config.Networks) > 0 {
		raw, err := p.service.Execute(ctx, hyperv.Request{Action: "network.switches"})
		if err != nil {
			return fmt.Errorf("读取 Hyper-V 虚拟交换机: %w", err)
		}
		var discovered []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &discovered); err != nil {
			return fmt.Errorf("解析 Hyper-V 虚拟交换机: %w", err)
		}
		available := make(map[string]bool, len(discovered))
		for _, item := range discovered {
			available[strings.ToLower(item.Name)] = true
		}
		for _, network := range config.Networks {
			if !available[strings.ToLower(network.Switch)] {
				return fmt.Errorf("线路 %q 指向的 Hyper-V 交换机 %q 当前未发现", network.Name, network.Switch)
			}
		}
	}

	paths := []string{}
	pools := make(map[host.ID]hyperv.StoragePool, len(config.StoragePools))
	for _, pool := range config.StoragePools {
		pools[pool.ID] = pool
		paths = append(paths, pool.Locations...)
	}
	if len(paths) > 0 {
		raw, err := p.service.Execute(ctx, hyperv.Request{Action: "storage.validate", Params: marshalJSON(map[string]any{"paths": paths})})
		if err != nil {
			return fmt.Errorf("验证存储目录: %w", err)
		}
		var result struct {
			Locations []struct {
				Path  string `json:"path"`
				Error string `json:"error"`
			} `json:"locations"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return fmt.Errorf("解析存储目录验证结果: %w", err)
		}
		for _, location := range result.Locations {
			if location.Error != "" {
				return fmt.Errorf("存储目录 %q 无法使用: %s", location.Path, location.Error)
			}
		}
	}
	if p.service.Ledger == nil {
		return nil
	}
	raw, err := p.service.Execute(ctx, hyperv.Request{Action: "instance.records"})
	if err != nil {
		return fmt.Errorf("检查存储池占用: %w", err)
	}
	var records []struct {
		State        string  `json:"state"`
		PoolID       host.ID `json:"poolId"`
		Location     string  `json:"location"`
		DataPoolID   host.ID `json:"dataPoolId"`
		DataLocation string  `json:"dataLocation"`
	}
	if err := json.Unmarshal(raw, &records); err != nil {
		return fmt.Errorf("解析存储池占用: %w", err)
	}
	check := func(id host.ID, location, state string) error {
		pool, exists := pools[id]
		if !exists {
			return fmt.Errorf("存储池 %d 仍被状态为 %s 的实例占用", id, state)
		}
		for _, path := range pool.Locations {
			if strings.EqualFold(filepath.Clean(path), filepath.Clean(location)) {
				return nil
			}
		}
		return fmt.Errorf("存储目录 %q 仍被状态为 %s 的实例占用", location, state)
	}
	for _, record := range records {
		if record.State == "deleted" {
			continue
		}
		if err := check(record.PoolID, record.Location, record.State); err != nil {
			return err
		}
		if record.DataPoolID != 0 {
			if err := check(record.DataPoolID, record.DataLocation, record.State); err != nil {
				return err
			}
		}
	}
	return nil
}

func marshalJSON(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return data
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	mode := os.FileMode(0600)
	if current, statErr := os.Stat(path); statErr == nil {
		mode = current.Mode().Perm()
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	return writeAtomic(path, data, mode)
}

func writePrivate(path string, value []byte) error {
	return writeAtomic(path, value, 0600)
}

func removeIfPresent(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
