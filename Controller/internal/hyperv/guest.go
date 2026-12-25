package hyperv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "embed"
	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

//go:embed guest-net.ps1
var windowsNetwork string

//go:embed guest-net.sh
var linuxNetwork string

//go:embed guest-password.ps1
var windowsPassword string

//go:embed guest-grow-root.sh
var linuxGrowRoot string

//go:embed guest-grow-root.ps1
var windowsGrowRoot string

func (s *Service) gracefulGuestPower(ctx context.Context, b Binding, action string) (any, error) {
	v, err := s.observe(ctx, b)
	if err != nil {
		return nil, err
	}
	if v.State == "Off" && action == "shutdown" {
		return v, nil
	}
	if v.State != "Running" {
		return nil, domain.ErrGuestRunning
	}
	if status, ok := s.Guest.(interface {
		Status(context.Context, Binding) (host.GuestStatus, error)
	}); ok {
		snapshot, statusErr := status.Status(ctx, b)
		if statusErr != nil || snapshot.State != host.GuestOnline || snapshot.Environment == nil ||
			!slices.Contains(snapshot.Environment.Capabilities, "exec") {
			raw, err := s.Platform.Execute(ctx, "power", map[string]any{"vmId": b.VMID, "action": action})
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, err
			}
			return v.enrich(b), nil
		}
	}
	script := `set -eu
printf '{"scheduled":true}\n'
if command -v systemctl >/dev/null && [ -d /run/systemd/system ]; then
    systemctl --no-block poweroff
elif [ -x /sbin/poweroff ]; then
    /sbin/poweroff
elif command -v busybox >/dev/null; then
    busybox poweroff
else
    printf 'Guest has no supported poweroff command\n' >&2
    exit 1
fi`
	if b.GuestOS == "windows" {
		script = `$ErrorActionPreference='Stop'; & "$env:WINDIR\System32\shutdown.exe" /s /t 0; if($LASTEXITCODE){throw "shutdown.exe returned $LASTEXITCODE"}; '{"scheduled":true}'`
	}
	_, guestErr := s.Guest.Run(ctx, b, script, nil)
	// A fast Windows shutdown can close the control socket before the
	// process status is read; Hyper-V power state remains authoritative.
	wait := 90 * time.Second
	if guestErr != nil {
		wait = 12 * time.Second
	}
	until, stop := context.WithTimeout(ctx, wait)
	defer stop()
	for until.Err() == nil {
		v, err = s.observe(until, b)
		if err == nil && v.State == "Off" {
			if action == "shutdown" {
				return v, nil
			}
			raw, err := s.Platform.Execute(ctx, "power", map[string]any{"vmId": b.VMID, "action": "start"})
			if err != nil {
				return nil, err
			}
			if err = json.Unmarshal(raw, &v); err != nil {
				return nil, err
			}
			return v.enrich(b), nil
		}
		select {
		case <-until.Done():
		case <-time.After(750 * time.Millisecond):
		}
	}
	return nil, errors.Join(guestErr, domain.ErrGuestShutdown)
}

func (s *Service) guestAction(ctx context.Context, b Binding, r Request) (any, error) {
	if r.Action == "network.enabled" {
		p, e := params[struct {
			AttachmentID  host.ID
			Enabled       *bool
			EgressBitsSec *uint64
		}](r.Params)
		if e != nil {
			return nil, e
		}
		if p.Enabled == nil && p.EgressBitsSec == nil {
			return nil, errors.New("enabled or egressBitsSec is required")
		}
		n, e := b.nic(p.AttachmentID)
		if e != nil {
			return nil, e
		}
		if p.Enabled != nil && *p.Enabled && n.Switch == "" {
			return nil, errors.New("attachment has no configured virtual switch")
		}
		return s.Platform.Execute(ctx, "nic", map[string]any{"vmId": b.VMID, "mac": n.MAC, "switch": n.Switch, "enabled": p.Enabled, "egress": p.EgressBitsSec})
	}
	if s.Guest == nil || b.GuestOS == "" {
		return nil, domain.ErrGuestBinding
	}
	switch r.Action {
	case "guest.activate-data":
		p, err := params[struct {
			VolumeID  host.ID
			SizeBytes uint64
		}](r.Params)
		if err != nil {
			return nil, err
		}
		// A remote request may only mount an existing Windows volume.
		return s.activateWindowsData(ctx, b, p.VolumeID, p.SizeBytes, "")
	case "guest.grow-root":
		script := linuxGrowRoot
		if b.GuestOS == "windows" {
			script = windowsGrowRoot
		} else if b.GuestOS != "linux" {
			return nil, domain.ErrGuestFilesystem
		}
		return s.Guest.Run(ctx, b, script, nil)
	case "network.apply":
		p, e := params[struct {
			AttachmentID  host.ID
			CIDR, Gateway string
			DNS           []string
		}](r.Params)
		if e != nil {
			return nil, e
		}
		n, e := b.nic(p.AttachmentID)
		if e != nil {
			return nil, e
		}
		prefix, e := netip.ParsePrefix(p.CIDR)
		if e != nil || !prefix.Addr().Is4() || !prefix.Addr().IsGlobalUnicast() || prefix.Bits() < 1 || prefix.Bits() > 32 {
			return nil, domain.ErrStaticIP
		}
		if n.Role == host.NATNetwork {
			pool, _ := netip.ParsePrefix(n.NATPool)
			if !pool.Contains(prefix.Addr()) {
				return nil, domain.ErrNATPool
			}
		}
		if n.Role == host.VPCNetwork && p.Gateway != "" {
			return nil, domain.ErrVPCGateway
		}
		if p.Gateway != "" {
			g, e := netip.ParseAddr(p.Gateway)
			if e != nil || !g.Is4() || !prefix.Contains(g) || g == prefix.Addr() {
				return nil, domain.ErrStaticGateway
			}
		}
		if len(p.DNS) > 4 {
			return nil, domain.ErrDNSCount
		}
		for _, v := range p.DNS {
			a, e := netip.ParseAddr(v)
			if e != nil || !a.Is4() || !a.IsGlobalUnicast() {
				return nil, domain.ErrDNSAddress
			}
		}
		state, e := s.observe(ctx, b)
		if e != nil {
			return nil, e
		}
		known := false
		for _, a := range state.NICs {
			if a.ID == n.ID && a.Static {
				known = true
			}
		}
		if !known {
			return nil, domain.ErrStaticMAC
		}
		if n.Role == host.NATNetwork {
			if e = s.setMappingTarget(ctx, b, n.ID, prefix.Addr().String()); e != nil {
				return nil, e
			}
		}
		var out json.RawMessage
		if b.GuestOS == "windows" {
			v := map[string]any{"mac": n.MAC, "address": prefix.Addr().String(), "prefix": prefix.Bits(), "gateway": p.Gateway, "dns": p.DNS}
			out, e = s.Guest.Run(ctx, b, windowsNetwork, bytes.NewReader(marshal(v)))
		} else {
			input := fmt.Sprintf("%s\n%s\n%s\n%s\n", strings.ToLower(n.MAC), prefix.String(), p.Gateway, strings.Join(p.DNS, ","))
			out, e = s.Guest.Run(ctx, b, linuxNetwork, strings.NewReader(input))
		}
		if e != nil {
			return nil, e
		}
		if n.Role == host.NATNetwork {
			return out, s.recordMappingTarget(ctx, b, n.ID, prefix.Addr().String())
		}
		return out, nil
	case "guest.password":
		p, e := params[struct{ Username, SecretRef, Password string }](r.Params)
		if e != nil {
			return nil, e
		}
		if p.Username == "" || len(p.Username) > 64 || strings.ContainsAny(p.Username, "\r\n\x00:\\/ @") || (p.SecretRef == "") == (p.Password == "") {
			return nil, domain.ErrGuestAccount
		}
		v := []byte(p.Password)
		if p.SecretRef != "" {
			if s.Config.SecretRoot == "" || !filepath.IsLocal(p.SecretRef) || filepath.Base(p.SecretRef) != p.SecretRef {
				return nil, domain.ErrGuestSecret
			}
			file, err := secureFile(s.Config.SecretRoot, filepath.Join(s.Config.SecretRoot, p.SecretRef))
			if err != nil {
				return nil, err
			}
			v, e = readSecret(file)
			if e != nil {
				return nil, e
			}
		}
		defer clear(v)
		if len(v) < 1 || bytes.ContainsAny(v, "\r\n\x00") {
			return nil, domain.ErrGuestPassword
		}
		if b.GuestOS == "windows" {
			body := marshal(map[string]string{"username": p.Username, "password": string(v)})
			defer clear(body)
			return s.Guest.Run(ctx, b, windowsPassword, bytes.NewReader(body))
		}
		payload := append([]byte(p.Username+":"), v...)
		defer clear(payload)
		payload = append(payload, '\n')
		return s.Guest.Run(ctx, b, `set -eu; /usr/sbin/chpasswd; printf '{"changed":true}\n'`, bytes.NewReader(payload))
	}
	return nil, os.ErrInvalid
}
