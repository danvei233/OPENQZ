package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

func (p *Provider) DialVNC(ctx context.Context, b hyperv.Binding) (net.Conn, string, error) {
	m, ok := p.machine(b.VMID)
	if !ok || m.ID != b.ID {
		return nil, "", domain.ErrPVEIdentity
	}
	if _, e := p.config(ctx, m); e != nil {
		return nil, "", domain.ErrPVEIdentity
	}
	path := fmt.Sprintf("/nodes/%s/qemu/%d/vncproxy", p.cfg.Node, m.VMID)
	raw, e := p.run(ctx, "pvesh", "create", path, "--websocket", "1", "--generate-password", "1", "--output-format", "json")
	var proxy struct {
		Port     json.Number `json:"port"`
		Password string      `json:"password"`
	}
	if e != nil || json.Unmarshal(raw, &proxy) != nil || proxy.Password == "" {
		return nil, "", errors.New("PVE 创建临时 VNC 代理失败")
	}
	port, err := proxy.Port.Int64()
	if err != nil || port < 5900 || port > 5999 {
		return nil, "", errors.New("PVE 返回的控制台端口无效")
	}
	d := net.Dialer{Timeout: 4 * time.Second}
	conn, e := d.DialContext(ctx, "tcp", fmt.Sprintf("localhost:%d", port))
	if e != nil {
		return nil, "", errors.New("PVE 本地 VNC 代理未就绪")
	}
	if _, e = p.config(ctx, m); e != nil {
		conn.Close()
		return nil, "", domain.ErrPVEIdentity
	}
	return conn, proxy.Password, nil
}
