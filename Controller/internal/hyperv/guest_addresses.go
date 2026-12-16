package hyperv

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	host "openqz/controller/sdk/host/v1"
)

// PVE reports the bridge/MAC but has no guest IPs without an in-guest probe.
// This optional read shares the inventory query TTL and a single deadline per batch.
func (s *Service) guestAddresses(ctx context.Context, vms []Observed, bindings []Binding) {
	if s.Config.VSOCK == nil || s.Guest == nil {
		return
	}
	// A confirmed static address remains useful when a Guest probe times out
	// during boot. Only use it for the exact VM/attachment that applied it.
	known := make(map[[2]host.ID]string)
	if s.Ledger != nil {
		var rows []identity
		if err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND kind=?", s.Config.HostID, "nat-address").Find(&rows).Error; err == nil {
			for _, row := range rows {
				known[[2]host.ID{row.Scope, row.ID}] = row.Ref
			}
		}
	}
	life, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var g errgroup.Group
	g.SetLimit(4)
	for i := range vms {
		v := &vms[i]
		if len(v.NICs) == 0 || v.State != "Running" {
			continue
		}
		for _, b := range bindings {
			if b.ID != v.ID {
				continue
			}
			g.Go(func() error {
				defer func() {
					for j, n := range v.NICs {
						if ip := known[[2]host.ID{v.ID, n.ID}]; n.Role == host.NATNetwork && ip != "" && len(n.Addresses) == 0 {
							v.NICs[j].Addresses = []string{ip}
						}
					}
				}()
				if life.Err() != nil {
					return nil
				}
				script := `ip -j address show`
				if b.GuestOS == "windows" {
					script = `$list=@([Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces() | ForEach-Object { $a=$_; $ips=@($a.GetIPProperties().UnicastAddresses | ForEach-Object { @{local=$_.Address.ToString()} }); @{address=$a.GetPhysicalAddress().ToString();addr_info=$ips} });ConvertTo-Json -InputObject $list -Depth 5 -Compress`
				}
				raw, e := s.Guest.Run(life, b, script, nil)
				if e != nil {
					return nil
				}
				var rows []struct {
					Address string
					IPs     []struct{ Local string } `json:"addr_info"`
				}
				if json.Unmarshal(raw, &rows) != nil {
					return nil
				}
				for _, row := range rows {
					mac := strings.NewReplacer(":", "", "-", "").Replace(row.Address)
					for j, n := range v.NICs {
						if !strings.EqualFold(n.MAC, mac) {
							continue
						}
						for _, ip := range row.IPs {
							if a, e := netip.ParseAddr(ip.Local); e == nil && a.Is4() && a.IsGlobalUnicast() {
								v.NICs[j].Addresses = append(v.NICs[j].Addresses, a.String())
							}
						}
					}
				}
				return nil
			})
			break
		}
	}
	_ = g.Wait()
}
