package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"openqz/controller/internal/hostcontrol"
	"openqz/controller/internal/hostdesktop"
	"openqz/controller/internal/hostpipe"
	hostwire "openqz/host-protocol"
)

type machine struct {
	dir, system, identity string
	transport             *http.Transport
	readyPID              uint32
	quit                  func()
}

func (m *machine) Inspect() (hostdesktop.Binding, error) {
	var state hostdesktop.Binding
	if _, err := os.Lstat(m.identity); errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	client, id, err := hostcontrol.Load(m.identity)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, fmt.Errorf("读取本机绑定失败，请检查 state 目录及权限：%w", err)
	}
	state.HostID = id.HostID
	state.Origin = client.Origin()
	status, err := hostpipe.Status()
	if err != nil {
		return state, fmt.Errorf("查询控制器服务失败：%w", err)
	}
	state.Running = status.State == svc.Running || status.State == svc.StartPending
	// SCM reports running before the plugin runtime and the local pipe are ready.
	if status.State == svc.Running {
		if status.ProcessId != 0 && m.readyPID == status.ProcessId {
			state.Ready = true
			return state, nil
		}
		probe := http.Client{Transport: m.transport, Timeout: time.Second}
		if resp, err := probe.Get("http://controller.local/api/v1/status"); err == nil {
			state.Ready = resp.StatusCode == 200
			if state.Ready {
				m.readyPID = status.ProcessId
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
	} else {
		m.readyPID = 0
	}
	return state, nil
}

// Use the same SCM PID-checked pipe as the panel API. Never follow redirects.
func (m *machine) PanelIndex(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://controller.local/", nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return nil, errors.New("控制器首页不可用")
	}
	const maxIndex = 256 << 10
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxIndex+1))
	if err != nil || len(page) > maxIndex {
		return nil, errors.New("读取控制器首页失败")
	}
	return page, nil
}

func (m *machine) setup(ctx context.Context, flag string) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(m.system, `WindowsPowerShell\v1.0\powershell.exe`),
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(m.dir, "Initialize.ps1"), flag)
	cmd.Dir = m.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg := strings.TrimSpace(string(output))
	if strings.Contains(msg, "Hyper-V Virtual Machine Management") || strings.Contains(msg, "Get-VMHost") {
		return errors.New("请启用 Hyper-V 和 PowerShell 管理模块，并启动 Hyper-V 虚拟机管理服务 (VMMS)。")
	}
	return fmt.Errorf("初始化失败，请检查应用程序事件日志：%w · %s", err, msg)
}

func (m *machine) Pair(ctx context.Context, origin string, show func(hostwire.Pairing)) error {
	c, err := hostcontrol.New(origin)
	if err != nil {
		return err
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	if err = m.setup(ctx, "-PrepareOnly"); err != nil {
		return err
	}
	_, err = c.Pair(ctx, m.identity, name, "hyperv", show)
	if err != nil {
		return fmt.Errorf("配对失败，请检查主控地址和 HTTPS 证书：%w", err)
	}
	return nil
}

func (m *machine) Resume(ctx context.Context) error {
	err := m.setup(ctx, "-ResumeOnly")
	if _, e := os.Lstat(m.identity); errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return err
}

func (m *machine) Unbind(ctx context.Context, localOnly bool) error {
	client, id, err := hostcontrol.Load(m.identity)
	if err != nil {
		return err
	}
	if !localOnly {
		if err := client.Unbind(ctx, id); err != nil {
			return fmt.Errorf("主控未确认解绑，可重试或仅解除本机绑定：%w", err)
		}
	}
	if err := stopController(ctx); err != nil {
		return err
	}
	// The service may already have retired the credentials after a kick.
	_, current, err := hostcontrol.Load(m.identity)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Binding != id.Binding {
		return errors.New("本机绑定已变化，请刷新后重试")
	}
	return hostcontrol.RemoveIdentity(m.identity)
}

func stopController(ctx context.Context) error {
	if err := hostpipe.ManualStart(); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(hostpipe.ServiceName)
	if err != nil {
		return err
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		state, err := s.Query()
		if err != nil {
			return err
		}
		switch state.State {
		case svc.Stopped:
			return nil
		case svc.Running:
			if _, err = s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) && !errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("等待服务停止超时，请检查服务后重试")
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (m *machine) Uninstall() error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\OpenQZ\Controller`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf("读取安装信息失败，请从 Windows 已安装的应用中卸载：%w", err)
	}
	defer k.Close()
	code, _, err := k.GetStringValue("ProductCode")
	if err != nil {
		return err
	}
	id, err := windows.GUIDFromString(code)
	if err != nil {
		return errors.New("安装包标识无效，请通过 Windows 卸载")
	}
	cmd := exec.Command(filepath.Join(m.system, "msiexec.exe"), "/x", id.String(), "/passive", "/norestart")
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	m.quit()
	return nil
}
