package hyperv

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type Rule struct {
	ID        string `json:"id,omitempty"`
	Label     string `json:"comment"`
	Interface string `json:"interface"`
	External  string `json:"wan_port"`
	IP        string `json:"lan_addr"`
	Internal  string `json:"lan_port"`
	Protocol  string `json:"protocol"`
	Enabled   string `json:"enabled"`
	Source    string `json:"src_addr"`
}
type mapping struct {
	ID           host.ID `json:"id"`
	AttachmentID host.ID `json:"attachmentId"`
	Rule         Rule    `json:"rule"`
	RescuePort   uint16  `json:"rescuePort,omitempty"`
	LegacyPort   uint16  `json:"legacyPort,omitempty"`
}

// An imported out-of-range port keeps its original pair, without making
// that port available for allocation or colliding with a new pool pair.
func (s *Service) pairedPort(row mapping) (uint16, error) {
	return pairedPort(s.Config, row)
}

func pairedPort(c Config, row mapping) (uint16, error) {
	p, err := strconv.ParseUint(row.Rule.External, 10, 16)
	if err != nil || p == 0 || c.ForwardPortStart == 0 || c.VsockPortStart == 0 {
		return 0, domain.ErrMappingRange
	}
	port := uint16(p)
	if port >= c.ForwardPortStart && port <= c.ForwardPortEnd {
		return c.VsockPortStart + (port - c.ForwardPortStart), nil
	}
	if row.LegacyPort == port && (port < c.VsockPortStart || port > c.VsockPortEnd) {
		return port, nil
	}
	return 0, domain.ErrMappingRange
}

// CheckPortPairs runs under the host settings write lock before persisting
// a range change. Include imported ports even when outside the active pool.
func (s *Service) CheckPortPairs(ctx context.Context, next Config) error {
	if s.Ledger == nil || (s.Config.ForwardPortStart == next.ForwardPortStart && s.Config.ForwardPortEnd == next.ForwardPortEnd &&
		s.Config.VsockPortStart == next.VsockPortStart && s.Config.VsockPortEnd == next.VsockPortEnd && s.Config.RescueIP == next.RescueIP) {
		return nil
	}
	if first, last := next.VsockPortStart, next.VsockPortEnd; first != 0 {
		var count int64
		if err := s.Ledger.db.WithContext(ctx).Model(&webForward{}).
			Where("host_id=? AND (host_port BETWEEN ? AND ? OR https_host_port BETWEEN ? AND ?)", s.Config.HostID, first, last, first, last).
			Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return errors.New("灾备 vsock 端口池与已有 Web 建站转发端口重叠")
		}
	}
	rows, err := s.registeredMappings(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		before, oldErr := s.pairedPort(row.mapping)
		after, newErr := pairedPort(next, row.mapping)
		if newErr != nil || (oldErr == nil && before != after) ||
			(row.RescuePort != 0 && (row.RescuePort != after || s.Config.RescueIP != next.RescueIP)) {
			return fmt.Errorf("设置会影响实例 %d 已用端口 %s 的映射或灾备，请先迁移该映射", row.instanceID, row.Rule.External)
		}
	}
	return nil
}

// Include rules maintained outside the controller without returning router
// credentials, labels, or private addresses to the port picker.
func (s *Service) forwardPorts(ctx context.Context) (any, error) {
	if s.Router == nil {
		return nil, domain.ErrRouterMissing
	}
	rules, err := s.Router.List(ctx)
	if err != nil {
		return nil, err
	}
	records, err := s.registeredMappings(ctx)
	if err != nil {
		return nil, err
	}
	pool, err := s.poolUsage(records, rules)
	if err != nil {
		return nil, err
	}
	return map[string]any{"start": s.Config.ForwardPortStart, "end": s.Config.ForwardPortEnd, "occupied": pool.occupied}, nil
}

type registeredMapping struct {
	mapping
	instanceID host.ID
}

func (s *Service) registeredMappings(ctx context.Context) ([]registeredMapping, error) {
	var records []mappingRow
	if err := s.Ledger.db.WithContext(ctx).Where("host_id = ?", s.Config.HostID).Order("instance_id, id").Find(&records).Error; err != nil {
		return nil, err
	}
	rows := make([]registeredMapping, 0, len(records))
	for _, record := range records {
		row, err := params[mapping]([]byte(record.Payload))
		if err != nil {
			return nil, err
		}
		rows = append(rows, registeredMapping{row, record.InstanceID})
	}
	return rows, nil
}

type poolUsage struct {
	occupied              []int
	local, peer, external int
}

// Count each fixed pair once, even for overlapping ranges, or if a local
// registration is temporarily missing on the router.
func (s *Service) poolUsage(records []registeredMapping, rules []Rule) (poolUsage, error) {
	low, high := int(s.Config.ForwardPortStart), int(s.Config.ForwardPortEnd)
	usage := poolUsage{occupied: []int{}}
	if low == 0 || high < low {
		return usage, nil
	}
	const (
		external = 1
		peer     = 2
		local    = 3
	)
	used := make([]byte, high-low+1)
	for _, record := range records {
		port, err := strconv.ParseUint(record.Rule.External, 10, 16)
		if err != nil || port == 0 {
			return usage, domain.ErrRouterRange
		}
		if int(port) >= low && int(port) <= high {
			used[int(port)-low] = local
		}
	}
	prefix := fmt.Sprintf("OQZ-%d-", s.Config.HostID)
	for _, rule := range rules {
		kind := byte(external)
		if strings.HasPrefix(rule.Label, "OQZ-") && !strings.HasPrefix(rule.Label, prefix) {
			kind = peer
		}
		for _, token := range strings.Split(rule.External, ",") {
			a, b, interval := strings.Cut(strings.TrimSpace(token), "-")
			if !interval {
				b = a
			}
			lo, e1 := strconv.ParseUint(strings.TrimSpace(a), 10, 16)
			hi, e2 := strconv.ParseUint(strings.TrimSpace(b), 10, 16)
			if e1 != nil || e2 != nil || lo == 0 || lo > hi {
				return usage, domain.ErrRouterRange
			}
			for port := max(low, int(lo)); port <= min(high, int(hi)); port++ {
				used[port-low] = max(used[port-low], kind)
			}
		}
	}
	for index, kind := range used {
		switch kind {
		case local:
			usage.local++
		case peer:
			usage.peer++
		case external:
			usage.external++
		default:
			continue
		}
		usage.occupied = append(usage.occupied, index+low)
	}
	return usage, nil
}

func labell(s *Service, b Binding, id host.ID) string {
	return fmt.Sprintf("OQZ-%d-%d-%d", s.Config.HostID, b.ID, id)
}
func ruleExpected(expected, actual Rule) bool {
	return expected.Label == actual.Label && expected.Interface == actual.Interface && expected.External == actual.External && expected.IP == actual.IP && expected.Internal == actual.Internal && expected.Protocol == actual.Protocol && expected.Enabled == actual.Enabled && expected.Source == actual.Source && (expected.ID == "" || expected.ID == actual.ID)
}
func (s *Service) mappings(ctx context.Context, b Binding) ([]mapping, error) {
	var rows []mapping
	var data []mappingRow
	if e := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, b.ID).Order("id").Find(&data).Error; e != nil {
		return nil, e
	}
	for _, v := range data {
		p, e := params[mapping]([]byte(v.Payload))
		if e != nil {
			return nil, e
		}
		rows = append(rows, p)
	}
	return rows, nil
}

type mappingRow struct {
	HostID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID host.ID `gorm:"primaryKey;autoIncrement:false"`
	ID         host.ID `gorm:"primaryKey;autoIncrement:false"`
	Payload    string
}

// mappingInventory reads the router once for the host dashboard.
func (s *Service) mappingInventory(ctx context.Context) (any, error) {
	records, err := s.registeredMappings(ctx)
	if err != nil {
		return nil, err
	}
	var live []Rule
	var routerError string
	if s.Router != nil {
		var err error
		live, err = s.Router.List(ctx)
		if err != nil {
			routerError = err.Error()
		}
	}
	type entry struct {
		mapping
		InstanceID host.ID `json:"instanceId"`
		State      string  `json:"state"`
		HostPort   uint16  `json:"hostPort,omitempty"`
		VsockPort  uint16  `json:"vsockPort,omitempty"`
	}
	items := make([]entry, 0, len(records))
	byID := make(map[string]Rule, len(live))
	for _, rule := range live {
		byID[rule.ID] = rule
	}
	pool, err := s.poolUsage(records, live)
	if err != nil && routerError == "" {
		routerError = err.Error()
	}
	for _, record := range records {
		row := record.mapping
		item := entry{mapping: row, InstanceID: record.instanceID, State: "missing"}
		port, _ := strconv.ParseUint(row.Rule.External, 10, 16)
		if pair, err := s.pairedPort(row); err == nil {
			item.HostPort = uint16(port)
			item.VsockPort = pair
		}
		if s.Router == nil || routerError != "" {
			item.State = "unknown"
		} else {
			expected := row.Rule
			if row.RescuePort != 0 {
				expected.IP, expected.Internal = s.Config.RescueIP, portString(row.RescuePort)
			}
			if rule, ok := byID[expected.ID]; ok {
				item.State = "drifted"
				if ruleExpected(expected, rule) {
					item.State = "normal"
					if row.RescuePort != 0 {
						item.State = "rescue"
					}
				}
			}
		}
		items = append(items, item)
	}
	return map[string]any{
		"mappings": items, "routerConfigured": s.Router != nil, "routerError": routerError,
		"occupiedCount": len(pool.occupied), "localCount": pool.local, "peerCount": pool.peer, "externalCount": pool.external,
		"hostIp": s.Config.RescueIP, "displayAddress": s.Config.ForwardAddress,
		"forwardStart": s.Config.ForwardPortStart, "forwardEnd": s.Config.ForwardPortEnd,
		"vsockStart": s.Config.VsockPortStart, "vsockEnd": s.Config.VsockPortEnd,
		"remoteOnly": s.Config.VsockRemoteOnly,
	}, nil
}

func (mappingRow) TableName() string { return "hyperv_mappings" }

type natClaim struct {
	HostID       host.ID `gorm:"primaryKey;autoIncrement:false"`
	IP           string  `gorm:"primaryKey"`
	InstanceID   host.ID
	AttachmentID host.ID
}

// RestoreRescue clears only mappings this controller journaled before it
// changed the router. It runs on persistent-runner startup and graceful exit.
func (s *Service) RestoreRescue(ctx context.Context) error {
	if s.Router == nil {
		return nil
	}
	var errs error
	bindings, err := s.bindings(ctx)
	if err != nil {
		return err
	}
	for _, b := range bindings {
		rows, err := s.mappings(ctx, b)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		for _, m := range rows {
			if m.RescuePort == 0 {
				continue
			}
			_, err := s.nat(ctx, b, Request{Action: "nat.normal", Params: marshal(map[string]host.ID{"id": m.ID})})
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("restore rescue mapping %d for instance %d: %w", m.ID, b.ID, err))
			}
		}
	}
	return errs
}

func (s *Service) nat(ctx context.Context, b Binding, r Request) (any, error) {
	if r.Action == "nat.create" {
		s.Ledger.natMu.Lock()
		defer s.Ledger.natMu.Unlock()
	}
	if s.Router == nil {
		return nil, domain.ErrRouterMissing
	}
	rows, e := s.mappings(ctx, b)
	if e != nil {
		return nil, e
	}
	var live []Rule
	if r.Action != "nat.create" {
		live, e = s.Router.List(ctx)
		if e != nil {
			return nil, e
		}
	}
	if r.Action == "nat.list" {
		type status struct {
			mapping
			State string `json:"state"`
		}
		out := make([]status, 0, len(rows))
		for _, row := range rows {
			expect := row.Rule
			if row.RescuePort != 0 {
				expect.IP, expect.Internal = s.Config.RescueIP, portString(row.RescuePort)
			}
			st := "missing"
			for _, rule := range live {
				if rule.ID == expect.ID {
					st = "drifted"
					if ruleExpected(expect, rule) {
						st = "normal"
						if row.RescuePort != 0 {
							st = "rescue"
						}
					}
					break
				}
			}
			out = append(out, status{row, st})
		}
		return out, nil
	}
	p, e := params[struct {
		ID, AttachmentID                     host.ID
		Interface, IP, Protocol              string
		ExternalPort, InternalPort, HostPort uint16
	}](r.Params)
	if e != nil {
		return nil, e
	}
	if p.ID <= 0 {
		return nil, domain.ErrMappingID
	}
	var old mapping
	for _, item := range rows {
		if item.ID == p.ID {
			old = item
			break
		}
	}
	var actual Rule
	for _, v := range live {
		if (old.Rule.ID != "" && v.ID == old.Rule.ID) || (old.Rule.Label != "" && v.Label == old.Rule.Label) {
			if actual.ID != "" {
				return nil, domain.ErrMappingMultiple
			}
			actual = v
		}
	}
	db := s.Ledger.db.WithContext(ctx)
	if r.Action == "nat.create" {
		if old.ID != 0 {
			return nil, domain.ErrMappingExists
		}
		if s.Config.ForwardPortStart != 0 {
			if p.ExternalPort < s.Config.ForwardPortStart || p.ExternalPort > s.Config.ForwardPortEnd {
				return nil, domain.ErrMappingRange
			}
			var registered []mappingRow
			if err := db.Where("host_id=?", s.Config.HostID).Find(&registered).Error; err != nil {
				return nil, err
			}
			for _, record := range registered {
				item, err := params[mapping]([]byte(record.Payload))
				if err != nil {
					return nil, err
				}
				if item.Rule.External == portString(p.ExternalPort) {
					return nil, domain.ErrMappingConflict
				}
			}
		}
		if p.Interface == "" {
			p.Interface = s.Config.NATInterface
		}
		n, e := b.nic(p.AttachmentID)
		if e != nil {
			return nil, e
		}
		if n.Role != host.NATNetwork {
			return nil, domain.ErrMappingNetwork
		}
		ip, e := netip.ParseAddr(p.IP)
		if e != nil || !ip.Is4() || !ip.IsGlobalUnicast() || p.Interface == "" || p.ExternalPort == 0 || p.InternalPort == 0 || !slices.Contains([]string{"tcp", "udp", "tcp+udp"}, p.Protocol) {
			return nil, domain.ErrMappingFields
		}
		network, e := s.Ledger.ref(ctx, "nat-address", b.ID, p.AttachmentID)
		if e != nil || network != p.IP {
			return nil, domain.ErrMappingTarget
		}
		x := mapping{ID: p.ID, AttachmentID: p.AttachmentID, Rule: Rule{Label: labell(s, b, p.ID), Interface: p.Interface, External: portString(p.ExternalPort), IP: ip.String(), Internal: portString(p.InternalPort), Protocol: p.Protocol, Enabled: "yes"}}
		res, e := s.Router.Create(ctx, x.Rule)
		if e != nil {
			return nil, e
		}
		x.Rule = res
		if e = db.Create(&mappingRow{s.Config.HostID, b.ID, x.ID, string(marshal(x))}).Error; e != nil {
			rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			if cleanup := s.Router.Delete(rollback, res); cleanup != nil {
				return nil, errors.Join(domain.ErrMappingUnconfirmed, e, cleanup)
			}
			return nil, e
		}
		return x, nil
	}
	if old.ID == 0 || actual.ID == "" {
		return nil, domain.ErrRouterRuleMissing
	}
	expect := old.Rule
	if old.RescuePort != 0 {
		expect.IP = s.Config.RescueIP
		expect.Internal = portString(old.RescuePort)
	}
	pendingNormal := r.Action == "nat.normal" && old.RescuePort != 0 && ruleExpected(old.Rule, actual)
	if !ruleExpected(expect, actual) && !pendingNormal {
		return nil, domain.ErrRouterRuleChanged
	}
	switch r.Action {
	case "nat.update":
		if old.RescuePort != 0 {
			return nil, domain.ErrFailoverActive
		}
		if p.InternalPort == 0 {
			return nil, errors.New("provide a positive guest port")
		}
		want := actual
		want.Internal = portString(p.InternalPort)
		changed, err := s.Router.Replace(ctx, actual, want)
		if err != nil {
			return nil, err
		}
		old.Rule = changed
		return old, db.Model(&mappingRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: old.ID}).Update("payload", string(marshal(old))).Error
	case "nat.delete":
		if old.RescuePort != 0 {
			return nil, domain.ErrFailoverActive
		}
		if e = s.Router.Delete(ctx, actual); e != nil {
			return nil, e
		}
		return true, db.Delete(&mappingRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: p.ID}).Error
	case "nat.rescue":
		if s.Rescue == nil || s.Config.RescueIP == "" || old.RescuePort != 0 {
			return nil, domain.ErrFailoverNetwork
		}
		gp, _ := strconv.ParseUint(old.Rule.Internal, 10, 16)
		if s.Config.VsockPortStart != 0 {
			expected, err := s.pairedPort(old)
			if err != nil {
				return nil, err
			}
			if p.HostPort != expected {
				return nil, domain.FixedForwardPort(uint64(expected))
			}
		}
		if s.Config.VsockRemoteOnly && !remotePort(old.Rule.Internal) {
			return nil, domain.ErrRescueOnly
		}
		hp, e := s.Rescue.Start(ctx, b, uint16(gp), p.HostPort)
		if e != nil {
			return nil, e
		}
		want := actual
		want.IP = s.Config.RescueIP
		want.Internal = portString(hp)
		marked := old
		marked.RescuePort = hp
		// Journal the proposed target before touching the router. A timed-out
		// edit can be resolved by old/new target readback during recovery.
		save := func(m mapping) error {
			return db.Model(&mappingRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: p.ID}).Update("payload", string(marshal(m))).Error
		}
		if e = save(marked); e != nil {
			return nil, errors.Join(e, s.stopRescue(b.ID, uint16(gp), hp))
		}
		observed, editErr := s.Router.Replace(ctx, actual, want)
		if editErr != nil {
			if ruleExpected(actual, observed) {
				return nil, errors.Join(editErr, save(old), s.stopRescue(b.ID, uint16(gp), hp))
			}
			return nil, editErr
		}
		return marked, nil
	case "nat.normal":
		if old.RescuePort == 0 {
			return old, nil
		}
		if !pendingNormal {
			if _, e = s.Router.Replace(ctx, actual, old.Rule); e != nil {
				return nil, e
			}
		}
		gp, _ := strconv.ParseUint(old.Rule.Internal, 10, 16)
		hostPort := old.RescuePort
		old.RescuePort = 0
		persist := db.Model(&mappingRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: p.ID}).Update("payload", string(marshal(old))).Error
		if s.Rescue != nil {
			persist = errors.Join(persist, s.stopRescue(b.ID, uint16(gp), hostPort))
		}
		return old, persist
	}
	return nil, errors.New("unknown port mapping operation")
}
func portString(p uint16) string { return strconv.Itoa(int(p)) }

func (s *Service) stopRescue(id host.ID, guestPort, hostPort uint16) error {
	if precise, ok := s.Rescue.(interface {
		StopForward(host.ID, uint16, uint16) error
	}); ok {
		return precise.StopForward(id, guestPort, hostPort)
	}
	return s.Rescue.Stop(id, guestPort)
}
func (s *Service) setMappingTarget(ctx context.Context, b Binding, id host.ID, ip string) error {
	// An IP change that would strand existing rules requires moving those rules first.
	old, e := s.Ledger.ref(ctx, "nat-address", b.ID, id)
	if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
		return e
	}
	if e == nil && old != ip {
		rows, e := s.mappings(ctx, b)
		if e != nil {
			return e
		}
		for _, x := range rows {
			if x.AttachmentID == id {
				return domain.ErrMappingIP
			}
		}
	}
	db := s.Ledger.db.WithContext(ctx)
	return db.Transaction(func(tx *gorm.DB) error {
		claim := natClaim{s.Config.HostID, ip, b.ID, id}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim).Error; err != nil {
			return err
		}
		var existing natClaim
		if err := tx.Where("host_id=? AND ip=?", s.Config.HostID, ip).Take(&existing).Error; err != nil {
			return err
		}
		if existing != claim {
			return domain.ErrNATReserved
		}
		return nil
	})
}
func (s *Service) recordMappingTarget(ctx context.Context, b Binding, id host.ID, ip string) error {
	if strings.TrimSpace(ip) == "" {
		return errors.New("empty NAT target")
	}
	return s.Ledger.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("host_id=? AND kind=? AND scope=? AND id=?", s.Config.HostID, "nat-address", b.ID, id).
			Assign(identity{Ref: ip}).FirstOrCreate(&identity{}, identity{HostID: s.Config.HostID, Kind: "nat-address", Scope: b.ID, ID: id}).Error; err != nil {
			return err
		}
		return tx.Where("host_id=? AND instance_id=? AND attachment_id=? AND ip<>?", s.Config.HostID, b.ID, id, ip).Delete(&natClaim{}).Error
	})
}
