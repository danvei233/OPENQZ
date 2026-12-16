package hostcontrol

import (
	"bytes"
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	hostwire "openqz/host-protocol"
)

type remoteACME struct {
	Command     string                       `json:"command"`
	Directory   string                       `json:"directory"`
	Email       string                       `json:"email"`
	DNS         string                       `json:"dns"`
	Environment map[string]string            `json:"environment"`
	Hosts       map[int64]CertificateBinding `json:"hosts"`
}

func (h *Hub) certRequest(ctx context.Context, id int64, q hostwire.RemoteRequest) (hostwire.RemoteReply, error) {
	var r hostwire.RemoteReply
	data, e := json.Marshal(q)
	if e != nil {
		return r, e
	}
	o, e := h.ConsoleRequest(ctx, id, data)
	if e != nil {
		return r, e
	}
	if o.State != "succeeded" {
		return r, errors.New("节点未接受证书操作")
	}
	e = json.Unmarshal(o.Result, &r)
	return r, e
}
func validateCSR(domain, raw string) (*x509.CertificateRequest, error) {
	block, rest := pem.Decode([]byte(raw))
	if block == nil || len(rest) != 0 {
		return nil, ErrInvalid
	}
	c, e := x509.ParseCertificateRequest(block.Bytes)
	if e != nil || c.CheckSignature() != nil || len(c.DNSNames) != 1 || c.DNSNames[0] != domain || c.Subject.CommonName != domain || len(c.IPAddresses)+len(c.EmailAddresses)+len(c.URIs) != 0 {
		return nil, ErrInvalid
	}
	// Reject additional SAN forms/extensions that Go doesn't expose as names.
	if len(c.Extensions) != 1 || c.Extensions[0].Id.String() != "2.5.29.17" || len(domain) > 120 || !bytes.Equal(c.Extensions[0].Value, append([]byte{48, byte(len(domain) + 2), 130, byte(len(domain))}, domain...)) || c.Subject.String() != (pkix.Name{CommonName: domain}).String() {
		return nil, ErrInvalid
	}
	return c, nil
}
func (cfg remoteACME) issue(ctx context.Context, domain, raw string) ([]byte, error) {
	c, e := validateCSR(domain, raw)
	if e != nil {
		return nil, e
	}
	if e = os.MkdirAll(cfg.Directory, 0700); e != nil {
		return nil, e
	}
	certPath := filepath.Join(cfg.Directory, "certificates", domain+".crt")
	if data, e := os.ReadFile(certPath); e == nil {
		if b, _ := pem.Decode(data); b != nil {
			x, e := x509.ParseCertificate(b.Bytes)
			if e == nil && x.VerifyHostname(domain) == nil && time.Until(x.NotAfter) > 30*24*time.Hour && bytes.Equal(x.RawSubjectPublicKeyInfo, c.RawSubjectPublicKeyInfo) {
				return data, nil
			}
		}
	}
	path := filepath.Join(cfg.Directory, domain+".csr")
	if e = os.WriteFile(path, []byte(raw), 0600); e != nil {
		return nil, e
	}
	life, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(life, cfg.Command, "run", "--accept-tos", "--email", cfg.Email, "--path", cfg.Directory, "--csr", path, "--dns", cfg.DNS, "--renew-force")
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + cfg.Directory}
	for k, v := range cfg.Environment {
		if strings.Contains(k, "=") {
			return nil, ErrInvalid
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if e = cmd.Run(); e != nil {
		return nil, fmt.Errorf("lego 执行失败: %w", e)
	}
	return os.ReadFile(certPath)
}
