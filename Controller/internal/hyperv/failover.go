package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

type FailoverPolicy struct {
	HostID      host.ID    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	InstanceID  host.ID    `json:"instanceId" gorm:"primaryKey;autoIncrement:false"`
	Mode        string     `json:"mode"`
	Ports       string     `json:"ports"`
	ProbeTarget string     `json:"probeTarget"`
	Active      bool       `json:"active"`
	Pending     *bool      `json:"pending,omitempty"`
	Failures    int        `json:"failures"`
	Successes   int        `json:"successes"`
	LastError   string     `json:"lastError"`
	LastCheck   *time.Time `json:"lastCheck,omitempty"`
}

func (FailoverPolicy) TableName() string { return "hyperv_failover_policies" }

func (s *Service) failoverPolicy(ctx context.Context, b Binding) (FailoverPolicy, error) {
	policy := FailoverPolicy{HostID: s.Config.HostID, InstanceID: b.ID, Mode: "disabled", Ports: "all"}
	err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, b.ID).Take(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return policy, err
}

func (s *Service) saveFailoverPolicy(ctx context.Context, policy FailoverPolicy) error {
	return s.Ledger.db.WithContext(ctx).Save(&policy).Error
}

func (s *Service) guestOnline(ctx context.Context, b Binding) bool {
	reader, ok := s.Guest.(interface {
		Status(context.Context, Binding) (host.GuestStatus, error)
	})
	if !ok {
		return false
	}
	status, err := reader.Status(ctx, b)
	return err == nil && status.State == host.GuestOnline
}

func remotePort(port string) bool {
	return slices.Contains([]string{"22", "3389", "5900", "5985", "5986"}, port)
}

func (s *Service) failover(ctx context.Context, b Binding, r Request) (any, error) {
	policy, err := s.failoverPolicy(ctx, b)
	if err != nil {
		return nil, err
	}
	if r.Action == "guest.failover.get" {
		return map[string]any{"policy": policy, "guestOnline": s.guestOnline(ctx, b), "supported": s.Rescue != nil && s.Router != nil}, nil
	}
	if r.Action == "guest.failover.set" {
		input, err := params[struct {
			Mode        string `json:"mode"`
			Ports       string `json:"ports"`
			ProbeTarget string `json:"probeTarget"`
			Active      *bool  `json:"active,omitempty"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		if !slices.Contains([]string{"auto", "manual", "disabled"}, input.Mode) ||
			!slices.Contains([]string{"all", "remote"}, input.Ports) {
			return nil, domain.ErrFailoverPolicy
		}
		if input.Active != nil {
			input.Mode = "manual"
		}
		if input.Mode == "auto" {
			if err := validateProbeTarget(input.ProbeTarget); err != nil {
				return nil, err
			}
		}
		if input.Mode != "disabled" {
			if s.Rescue == nil || s.Router == nil || s.Config.RescueIP == "" {
				return nil, domain.ErrFailoverConfig
			}
			if _, err := s.failoverMappings(ctx, b, input.Ports); err != nil {
				return nil, err
			}
		}
		if input.Active != nil && *input.Active && !s.guestOnline(ctx, b) {
			return policy, domain.ErrFailoverOffline
		}
		// Keep the old policy eligible for reconciliation until every rule is direct.
		if input.Mode == "disabled" && (policy.Active || policy.Pending != nil) {
			if err := s.applyFailover(ctx, b, &policy, false); err != nil {
				return policy, err
			}
		}
		policy.Mode, policy.Ports, policy.ProbeTarget = input.Mode, input.Ports, input.ProbeTarget
		policy.Failures, policy.Successes, policy.LastError = 0, 0, ""
		if err := s.saveFailoverPolicy(ctx, policy); err != nil {
			return nil, err
		}
		if input.Active != nil {
			err = s.applyFailover(ctx, b, &policy, *input.Active)
		}
		return policy, err
	}
	// Guest RPC and ping can take seconds. Only lock the VM to commit a
	// still-current sample and update listeners/rules.
	online := policy.Mode != "disabled" && s.guestOnline(ctx, b)
	var result struct {
		Reachable bool `json:"reachable"`
	}
	var probeErr error
	if online && policy.Mode == "auto" {

		script := fmt.Sprintf("ping -c 1 -W 2 '%s' >/dev/null 2>&1; rc=$?; if [ \"$rc\" -eq 0 ]; then printf '{\"reachable\":true}'; else printf '{\"reachable\":false}'; fi", policy.ProbeTarget)
		if b.GuestOS == "windows" {
			script = fmt.Sprintf("$p=[Net.NetworkInformation.Ping]::new();try{$r=$p.Send('%s',2000);[pscustomobject]@{reachable=($r.Status -eq 'Success')}|ConvertTo-Json -Compress}catch [Net.NetworkInformation.PingException]{'{\"reachable\":false}'}finally{$p.Dispose()}", policy.ProbeTarget)
		}
		checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, runErr := s.Guest.Run(checkCtx, b, script, nil)
		probeErr = runErr
		cancel()
		if probeErr == nil {
			probeErr = json.Unmarshal(raw, &result)
		}
	}
	return s.Ledger.reconcile(ctx, b.ID, func() (any, error) {
		current, err := s.failoverPolicy(ctx, b)
		if err != nil {
			return nil, err
		}
		if current.Mode == "disabled" || current.Mode != policy.Mode || current.ProbeTarget != policy.ProbeTarget || current.Ports != policy.Ports || current.Active != policy.Active || current.Failures != policy.Failures || current.Successes != policy.Successes {
			return current, nil
		}
		policy = current
		if !online {
			policy.Failures, policy.Successes = 0, 0
			return policy, s.saveFailoverPolicy(ctx, policy)
		}
		if policy.Mode == "manual" {
			desired := policy.Active
			if policy.Pending != nil {
				desired = *policy.Pending
			}
			err = s.applyFailover(ctx, b, &policy, desired)
			return policy, err
		}
		now := time.Now().UTC()
		policy.LastCheck = &now
		if probeErr != nil {
			policy.Failures, policy.Successes = 0, 0
			policy.LastError = probeErr.Error()
			return policy, s.saveFailoverPolicy(ctx, policy)
		}
		policy.LastError = ""
		if result.Reachable {
			policy.Successes++
			policy.Failures = 0
		} else {
			policy.Failures++
			policy.Successes = 0
		}
		desired := policy.Active
		if policy.Pending != nil {
			desired = *policy.Pending
		}
		if policy.Failures >= 3 {
			desired = true
		}
		if policy.Successes >= 3 {
			desired = false
		}
		policy.Failures = min(policy.Failures, 3)
		policy.Successes = min(policy.Successes, 3)
		err = s.applyFailover(ctx, b, &policy, desired)
		return policy, err
	})
}

func (s *Service) failoverMappings(ctx context.Context, b Binding, scope string) ([]mapping, error) {
	if s.Config.ForwardPortStart == 0 || s.Config.VsockPortStart == 0 {
		return nil, domain.ErrForwardRangeCount
	}
	rows, err := s.mappings(ctx, b)
	if err != nil {
		return nil, err
	}
	selected := make([]mapping, 0, len(rows))
	for _, row := range rows {
		if (scope == "remote" || s.Config.VsockRemoteOnly) && !remotePort(row.Rule.Internal) {
			continue
		}
		if _, err := s.pairedPort(row); err != nil {
			return nil, fmt.Errorf("映射 %d 的公网端口须处于允许转发范围", row.ID)
		}
		selected = append(selected, row)
	}
	return selected, nil
}

func (s *Service) applyFailover(ctx context.Context, b Binding, policy *FailoverPolicy, active bool) error {
	rows, err := s.failoverMappings(ctx, b, policy.Ports)
	if err != nil {
		return err
	}
	// Persist intent before changing listeners or router rules.
	if policy.Active != active || policy.Pending != nil {
		policy.Pending = &active
		if err := s.saveFailoverPolicy(ctx, *policy); err != nil {
			return err
		}
	}
	selected := map[host.ID]bool{}
	for _, row := range rows {
		selected[row.ID] = true
	}
	all, err := s.mappings(ctx, b)
	if err != nil {
		return err
	}
	var live []Rule
	if active && len(rows) > 0 {
		live, err = s.Router.List(ctx)
		if err != nil {
			policy.LastError = err.Error()
			_ = s.saveFailoverPolicy(ctx, *policy)
			return err
		}
	}
	for _, row := range all {
		want := active && selected[row.ID]
		if want && row.RescuePort != 0 {
			expected := row.Rule
			expected.IP, expected.Internal = s.Config.RescueIP, portString(row.RescuePort)
			found := false
			for _, actual := range live {
				if ruleExpected(expected, actual) {
					found = true
					break
				}
				if ruleExpected(row.Rule, actual) {
					if _, err := s.nat(ctx, b, Request{Action: "nat.normal", Params: marshal(map[string]any{"id": row.ID})}); err != nil {
						return err
					}
					row.RescuePort = 0
					found = true
					break
				}
			}
			if !found {
				policy.LastError = fmt.Sprintf("映射 %d 的 iKuai 规则需要核验", row.ID)
				_ = s.saveFailoverPolicy(ctx, *policy)
				return errors.New(policy.LastError)
			}
		}
		if want == (row.RescuePort != 0) {
			if want {
				guest, _ := strconv.ParseUint(row.Rule.Internal, 10, 16)
				if _, err := s.Rescue.Start(ctx, b, uint16(guest), row.RescuePort); err != nil {
					policy.LastError = fmt.Sprintf("映射 %d 转发通道检查失败 · %v", row.ID, err)
					_ = s.saveFailoverPolicy(ctx, *policy)
					return err
				}
			}
			continue
		}
		action := "nat.normal"
		input := map[string]any{"id": row.ID}
		if want {
			action = "nat.rescue"
			pair, err := s.pairedPort(row)
			if err != nil {
				return err
			}
			input["hostPort"] = pair
		}
		if _, err := s.nat(ctx, b, Request{Action: action, Params: marshal(input)}); err != nil {
			policy.LastError = fmt.Sprintf("映射 %d 切换失败 · %v", row.ID, err)
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			saveErr := s.saveFailoverPolicy(saveCtx, *policy)
			cancel()
			return errors.Join(err, saveErr)
		}
	}
	policy.Active, policy.Pending = active, nil
	policy.LastError = ""
	return s.saveFailoverPolicy(ctx, *policy)
}

// RunFailover uses guest-side probes and the same instance mutation ledger as
// interactive operations. The loop stops with the controller lifetime.
func (s *Service) RunFailover(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		var policies []FailoverPolicy
		err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND mode<>?", s.Ledger.hostID, "disabled").Find(&policies).Error
		if err != nil {
			report(err)
			continue
		}
		for _, policy := range policies {
			opCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			_, err := s.Execute(opCtx, Request{Action: "guest.failover.check", InstanceID: policy.InstanceID, TaskID: host.ID(time.Now().UnixNano())})
			cancel()
			if err != nil && ctx.Err() == nil {
				report(fmt.Errorf("instance %d network failover: %w", policy.InstanceID, err))
			}
		}
		var webInstances []host.ID
		if err := s.Ledger.db.WithContext(ctx).Model(&webForward{}).Where("host_id=?", s.Ledger.hostID).Distinct().Pluck("instance_id", &webInstances).Error; err != nil {
			report(err)
			continue
		}
		for _, id := range webInstances {
			opCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			_, err := s.Execute(opCtx, Request{Action: "web.reconcile", InstanceID: id})
			cancel()
			if err != nil && ctx.Err() == nil {
				report(fmt.Errorf("instance %d web forwarding: %w", id, err))
			}
		}
	}
}
