package hostcontrol

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"openqz/domain"
	hostwire "openqz/host-protocol"
)

type CertificateBinding struct {
	Domain string `json:"domain"`
	Port   int    `json:"port"`
	Paused bool   `json:"paused,omitempty"`
}
type CertificateIssuer struct {
	Email       string            `json:"email"`
	DNS         string            `json:"dns"`
	Environment map[string]string `json:"environment"`
}

// Only credentials for the selected DNS provider may originate in the browser.
// Executables, account storage, wrappers and custom DNS hooks are deployment settings.
var providerKeys = map[string][]string{
	"cloudflare":   {"CF_DNS_API_TOKEN", "CF_ZONE_API_TOKEN"},
	"tencentcloud": {"TENCENTCLOUD_SECRET_ID", "TENCENTCLOUD_SECRET_KEY"},
	"alidns":       {"ALICLOUD_ACCESS_KEY", "ALICLOUD_SECRET_KEY"},
	"huaweicloud":  {"HUAWEICLOUD_ACCESS_KEY_ID", "HUAWEICLOUD_SECRET_ACCESS_KEY", "HUAWEICLOUD_REGION"},
}
var dnsSuffix = regexp.MustCompile(`[a-z]`)
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (b CertificateBinding) valid() bool {
	if b.Port < 8000 || b.Port > 8111 || len(b.Domain) > 120 {
		return false
	}
	parts := strings.Split(b.Domain, ".")
	if len(parts) < 2 || !dnsSuffix.MatchString(parts[len(parts)-1]) {
		return false
	}
	for _, v := range parts {
		if !dnsLabel.MatchString(v) {
			return false
		}
	}
	return true
}
func (c remoteACME) ready() bool {
	a, e := mail.ParseAddress(c.Email)
	if e != nil || a.Address != c.Email || c.DNS == "" {
		return false
	}
	keys, known := providerKeys[c.DNS]
	if !known {
		return true
	} // existing administrator-managed provider
	if c.DNS == "cloudflare" {
		return c.Environment[keys[0]] != "" || c.Environment["CLOUDFLARE_DNS_API_TOKEN"] != "" || (c.Environment["CF_API_EMAIL"] != "" && c.Environment["CF_API_KEY"] != "")
	}
	for _, k := range keys {
		if c.Environment[k] == "" {
			return false
		}
	}
	return true
}

type CertificateState struct {
	State     string    `json:"state"`
	Message   string    `json:"message"`
	CheckedAt time.Time `json:"checkedAt,omitempty,omitzero"`
	ExpiresAt time.Time `json:"expiresAt,omitempty,omitzero"`
	binding   CertificateBinding
	retry     time.Time
}
type CertificateView struct {
	Revision   string                       `json:"revision"`
	Command    string                       `json:"command"`
	Email      string                       `json:"email"`
	DNS        string                       `json:"dns"`
	Configured map[string]bool              `json:"configured"`
	Providers  map[string][]string          `json:"providers"`
	Ready      bool                         `json:"ready"`
	Hosts      map[int64]CertificateBinding `json:"hosts"`
	Status     map[int64]CertificateState   `json:"status"`
}
type certificateChannel interface {
	Online(int64) bool
	certRequest(context.Context, int64, hostwire.RemoteRequest) (hostwire.RemoteReply, error)
}
type Certificates struct {
	path    string
	channel certificateChannel
	mu      sync.Mutex
	status  map[int64]CertificateState
	wake    chan struct{}
	running int64
}

func NewCertificates(path string, h certificateChannel) *Certificates {
	return &Certificates{path: path, channel: h, status: map[int64]CertificateState{}, wake: make(chan struct{}, 1)}
}
func (m *Certificates) load() (remoteACME, string, error) {
	var c remoteACME
	raw, e := os.ReadFile(m.path)
	if e != nil || json.Unmarshal(raw, &c) != nil || !filepath.IsAbs(c.Command) || !filepath.IsAbs(c.Directory) {
		return c, "", domain.ErrCertConfig
	}
	if c.Hosts == nil {
		c.Hosts = map[int64]CertificateBinding{}
	}
	for id, b := range c.Hosts {
		if b.Port == 0 {
			b.Port = 8108
			c.Hosts[id] = b
		}
	}
	return c, fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
func (m *Certificates) View() (CertificateView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, rev, e := m.load()
	if e != nil {
		return CertificateView{}, e
	}
	v := CertificateView{Revision: rev, Command: c.Command, Email: c.Email, DNS: c.DNS, Providers: providerKeys, Configured: map[string]bool{}, Ready: c.ready(), Hosts: c.Hosts, Status: map[int64]CertificateState{}}
	for _, k := range providerKeys[c.DNS] {
		v.Configured[k] = c.Environment[k] != ""
	}
	for id, b := range c.Hosts {
		s := m.status[id]
		if s.binding != b {
			s = CertificateState{}
		}
		switch {
		case b.Paused:
			s.State = "paused"
			s.Message = "已暂停自动分发，新连接走主控中转"
		case !c.unique(b):
			s.State = "invalid"
			s.Message = "请检查节点域名、端口及重复绑定"
		case !v.Ready:
			s.State = "pending"
			s.Message = "请先完成签发设置"
		case !m.channel.Online(id):
			s.State = "offline"
			s.Message = "等待控制器上线"
		case s.State == "":
			s.State = "waiting"
			s.Message = "等待自动检查"
		}
		v.Status[id] = s
	}
	return v, nil
}
func (c remoteACME) unique(b CertificateBinding) bool {
	if !b.valid() {
		return false
	}
	n := 0
	for _, other := range c.Hosts {
		if strings.EqualFold(other.Domain, b.Domain) {
			n++
		}
	}
	return n == 1
}
func (m *Certificates) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *Certificates) change(revision string, edit func(*remoteACME) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running != 0 {
		return domain.ErrCertBusy
	}
	c, rev, e := m.load()
	if e != nil {
		return e
	}
	if revision != rev {
		return domain.ErrCertChanged
	}
	if e = edit(&c); e != nil {
		return e
	}
	raw, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	tmp, e := os.CreateTemp(filepath.Dir(m.path), ".acme-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	_, e = tmp.Write(raw)
	if e == nil {
		e = tmp.Sync()
	}
	closeErr := tmp.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = os.Rename(tmp.Name(), m.path); e != nil {
		return e
	}
	m.status = map[int64]CertificateState{}
	m.notify()
	return nil
}
func (m *Certificates) SetIssuer(rev string, in CertificateIssuer) error {
	return m.change(rev, func(c *remoteACME) error {
		keys, known := providerKeys[in.DNS]
		if !known && in.DNS != c.DNS {
			return domain.ErrCertIssuer
		}
		if in.DNS != c.DNS || c.Environment == nil {
			c.Environment = map[string]string{}
		}
		for k, v := range in.Environment {
			ok := false
			for _, allowed := range keys {
				if allowed == k {
					ok = true
				}
			}
			if !ok || strings.ContainsAny(v, "\x00\n\r") || len(v) > 4096 {
				return domain.ErrCertIssuer
			}
			if v != "" {
				c.Environment[k] = v
			}
		}
		c.Email = strings.TrimSpace(in.Email)
		c.DNS = in.DNS
		if !c.ready() {
			return domain.ErrCertIssuer
		}
		return nil
	})
}
func (m *Certificates) Bind(rev string, id int64, b CertificateBinding) error {
	b.Domain = strings.ToLower(strings.TrimSpace(b.Domain))
	return m.change(rev, func(c *remoteACME) error {
		c.Hosts[id] = b
		if id < 1 || !c.unique(b) {
			return domain.ErrCertHost
		}
		return nil
	})
}
func (m *Certificates) Queue(id int64, rev string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, current, e := m.load()
	if e != nil {
		return e
	}
	if current != rev {
		return domain.ErrCertChanged
	}
	b := c.Hosts[id]
	if !c.ready() || b.Paused || !c.unique(b) {
		return domain.ErrCertPending
	}
	if !m.channel.Online(id) {
		return ErrOffline
	}
	if id == m.running {
		return domain.ErrCertBusy
	}
	m.status[id] = CertificateState{State: "queued", Message: "等待签发检查", binding: b}
	m.notify()
	return nil
}
func (m *Certificates) Allows(id int64, url string) bool {
	if m == nil || url == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, _, e := m.load()
	b := c.Hosts[id]
	return e == nil && !b.Paused && c.unique(b) && url == fmt.Sprintf("wss://%s:%d/remote", b.Domain, b.Port)
}

// Run serializes lego account writes. Configuration edits and manual checks
// wake the same worker as the renewal timer, without blocking HTTP requests.
func (m *Certificates) Run(ctx context.Context) {
	if m.path == "" {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		c, _, err := m.load()
		if err == nil && c.ready() {
			for id := range c.Hosts {
				if ctx.Err() != nil {
					return
				}
				m.check(ctx, id)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
	}
}
func (m *Certificates) check(ctx context.Context, id int64) {
	m.mu.Lock()
	c, rev, err := m.load()
	b := c.Hosts[id]
	s := m.status[id]
	if err != nil || id <= 0 || b.Paused || !c.ready() || !c.unique(b) || !m.channel.Online(id) || m.running != 0 || (s.binding == b && time.Now().Before(s.retry)) {
		m.mu.Unlock()
		return
	}
	m.running = id
	s = CertificateState{State: "running", Message: "正在检查签名请求及证书有效期", binding: b}
	m.status[id] = s
	m.mu.Unlock()
	defer func() { m.mu.Lock(); defer m.mu.Unlock(); s.CheckedAt = time.Now(); m.status[id] = s; m.running = 0 }()
	fail := func(msg string) { s.State = "failed"; s.Message = msg; s.retry = time.Now().Add(time.Hour) }
	req := hostwire.RemoteRequest{Operation: "remote.csr", Domain: b.Domain, Port: b.Port}
	reply, err := m.channel.certRequest(ctx, id, req)
	if err != nil {
		fail("获取签名请求失败，请检查控制器连接与版本")
		return
	}
	if reply.CSR != "" {
		chain, e := c.issue(ctx, b.Domain, reply.CSR)
		if e != nil {
			fail("签发失败，请检查 DNS 凭据、域名和签发命令")
			return
		}
		if _, current, e := m.load(); e != nil || current != rev {
			fail("配置已改变，请重新检查")
			return
		}
		req.Operation = "remote.install"
		req.Certificate = string(chain)
		if _, e = m.channel.certRequest(ctx, id, req); e != nil {
			fail("安装失败，请检查证书链和节点监听端口")
			return
		}
	}
	s.State = "active"
	s.Message = "节点已确认有效证书"
	if data, e := os.ReadFile(filepath.Join(c.Directory, "certificates", b.Domain+".crt")); e == nil {
		if block, _ := pem.Decode(data); block != nil {
			if leaf, e := x509.ParseCertificate(block.Bytes); e == nil && leaf.VerifyHostname(b.Domain) == nil {
				s.ExpiresAt = leaf.NotAfter
			}
		}
	}
}

func (s *Service) CheckHost(ctx context.Context, id int64) error {
	_, err := s.repo.ActiveHost(ctx, id)
	return err
}
