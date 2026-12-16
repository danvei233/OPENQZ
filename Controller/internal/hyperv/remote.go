package hyperv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"openqz/controller/internal/guestservice"
	host "openqz/controller/sdk/host/v1"
	hostwire "openqz/host-protocol"
)

type vncProvider interface {
	DialVNC(context.Context, Binding) (net.Conn, string, error)
}

func (s *Service) checkRemote(ctx context.Context, q hostwire.RemoteRequest) (Binding, error) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	b, err := s.binding(ctx, host.ID(q.Instance))
	if err != nil || !strings.EqualFold(b.VMID, q.VM) {
		return Binding{}, errors.New("虚拟机绑定已变更，请重新打开实例")
	}
	if fast, ok := s.Platform.(interface{ runningVM(string, string) bool }); ok {
		if !fast.runningVM(b.VMID, q.Name) {
			return Binding{}, errors.New("请核对虚拟机名称和运行状态")
		}
		return b, nil
	}
	v, err := s.observe(ctx, b)
	if err != nil || v.Name != q.Name || v.State != "Running" {
		return Binding{}, errors.New("请核对虚拟机名称和运行状态")
	}
	return b, nil
}
func (s *Service) DialRemote(ctx context.Context, q hostwire.RemoteRequest) (net.Conn, string, error) {
	b, err := s.checkRemote(ctx, q)
	if err != nil {
		return nil, "", err
	}
	pve, isPVE := s.Platform.(vncProvider)
	d := net.Dialer{Timeout: 5 * time.Second}
	switch {
	case isPVE && q.Protocol == "vnc":
		return pve.DialVNC(ctx, b)
	case !isPVE && q.Protocol == "vmconnect":
		if uuid.Validate(b.VMID) != nil || len(b.VMID) != 36 {
			return nil, "", errors.New("虚拟机 GUID 无效")
		}
		up, err := openConsole(ctx, b.VMID)
		if err != nil {
			return nil, "", fmt.Errorf("控制台认证失败: %w", err)
		}
		return consoleBridge(ctx, up)
	case q.Protocol == "ssh" && b.GuestOS == "linux", q.Protocol == "rdp" && b.GuestOS == "windows":
		n, ok := s.Guest.(NativeGuest)
		if !ok {
			return nil, "", errors.New("请先启用 Guest 服务")
		}
		port := uint16(22)
		if b.GuestOS == "windows" {
			port = 3389
		}
		ready := make(chan int, 1)
		go func() {
			n.service.StartRemoteForward(ctx, b.ID, b.VMID, port, func(e guestservice.RescueEvent) {
				if e.State == "ready" {
					select {
					case ready <- e.HostPort:
					default:
					}
				}
			})
			close(ready)
		}()
		select {
		case p := <-ready:
			if p > 0 {
				c, e := d.DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(p))
				if e == nil {
					return c, "", nil
				}
			}
		case <-ctx.Done():
		case <-time.After(40 * time.Second):
		}
		return nil, "", errors.New("Guest 通道未就绪，请检查 Guest 在线状态或使用虚拟机控制台")
	}
	return nil, "", errors.New("请求的协议与节点或虚拟机系统类型不匹配")
}

// MS-RDPBCGR preconnection PDU v2. The only input is the validated local binding.
func preconnection(guid string) []byte {
	b := make([]byte, 92)
	binary.LittleEndian.PutUint32(b, 92)
	binary.LittleEndian.PutUint32(b[8:], 2)
	binary.LittleEndian.PutUint16(b[16:], 37)
	for i, c := range guid {
		b[18+i*2] = byte(c)
	}
	return b
}

// FreeRDP talks standard TLS RDP over the authenticated websocket. The host
// identity is consumed on the VMMS leg. A new certificate pins each browser leg.
func consoleBridge(ctx context.Context, up net.Conn) (net.Conn, string, error) {
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		up.Close()
		return nil, "", e
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(4 * time.Hour), DNSNames: []string{"console.invalid"}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		up.Close()
		return nil, "", e
	}
	browser, pipe := net.Pipe()
	go func() {
		defer pipe.Close()
		defer up.Close()
		stop := context.AfterFunc(ctx, func() { up.Close(); pipe.Close() })
		defer stop()
		pipe.SetDeadline(time.Now().Add(45 * time.Second))
		if !acceptConsoleHello(pipe) {
			return
		}
		client := tls.Server(pipe, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
		if client.HandshakeContext(ctx) != nil {
			return
		}
		// Each TLS leg has its own negotiated protocol. The GCC core blocks
		// must echo the selection on the receiving leg (MS-RDPBCGR 2.2.1.3.2,
		// 2.2.1.4.2). Never rewrite subsequent application data.
		if !forwardCore(up, client, true) || !forwardCore(client, up, false) {
			return
		}
		pipe.SetDeadline(time.Time{})
		go func() { defer up.Close(); defer pipe.Close(); io.Copy(up, client) }()
		io.Copy(client, up)
	}()
	return browser, fmt.Sprintf("%x", sha256.Sum256(der)), nil
}

func forwardCore(dst io.Writer, src io.Reader, fromClient bool) bool {
	var h [4]byte
	if _, err := io.ReadFull(src, h[:]); err != nil || h[0] != 3 || h[1] != 0 {
		return false
	}
	n := int(binary.BigEndian.Uint16(h[2:]))
	if n < 16 {
		return false
	}
	p := make([]byte, n)
	copy(p, h[:])
	if _, err := io.ReadFull(src, p[4:]); err != nil {
		return false
	}
	kind, offset, protocol := byte(0x0c), 8, uint32(1)
	if fromClient {
		kind, offset, protocol = 0xc0, 212, 2
	}
	for i := 7; i+offset+4 <= n; i++ {
		if p[i] != 1 || p[i+1] != kind {
			continue
		}
		length := int(binary.LittleEndian.Uint16(p[i+2:]))
		if length < offset+4 || i+length > n || binary.LittleEndian.Uint32(p[i+4:])>>16 != 8 {
			continue
		}
		binary.LittleEndian.PutUint32(p[i+offset:], protocol)
		break
	}
	_, err := dst.Write(p)
	return err == nil
}

func acceptConsoleHello(c net.Conn) bool {
	var head [4]byte
	if _, e := io.ReadFull(c, head[:]); e != nil || head[0] != 3 || head[1] != 0 {
		return false
	}
	n := int(binary.BigEndian.Uint16(head[2:])) - 4
	if n < 15 || n > 256 {
		return false
	}
	b := make([]byte, n)
	if _, e := io.ReadFull(c, b); e != nil || int(b[0]) != n-1 || b[1] != 0xe0 || b[n-8] != 1 || binary.LittleEndian.Uint16(b[n-6:]) != 8 || binary.LittleEndian.Uint32(b[n-4:]) != 1 {
		return false
	}
	_, e := c.Write([]byte{3, 0, 0, 19, 14, 208, 0, 0, 18, 52, 0, 2, 0, 8, 0, 1, 0, 0, 0})
	return e == nil
}
