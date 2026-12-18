package master

import (
	"fmt"
	"time"
)

// ExpiryGuard is set at startup, separately from editable business rules.
type ExpiryGuard struct {
	ArmOnSave   bool `json:"armOnSave"`
	BlockDelete bool `json:"blockDelete"`
	Disabled    bool `json:"disabled"`
}

func (s ExpirySettings) defaultRule() ExpiryRule {
	return ExpiryRule{Enabled: s.Enabled, Action: s.Action, GracePeriodHours: s.GracePeriodHours,
		StopAfterDays: s.StopAfterDays, DeleteAfterDays: s.DeleteAfterDays, DeleteFrom: s.DeleteFrom}
}

func validateExpiryRule(r ExpiryRule) error {
	if !validExpiryAction(r.Action) || r.GracePeriodHours < 0 || r.GracePeriodHours > 8760 {
		return ErrInvalid
	}
	if r.StopAfterDays < 0 || r.StopAfterDays > 3650 {
		return fmt.Errorf("%w: 停用天数应为 0 至 3650 天", ErrInvalid)
	}
	if r.DeleteAfterDays != 0 && (r.DeleteAfterDays <= r.StopAfterDays || r.DeleteAfterDays > 3650) {
		return fmt.Errorf("%w: 删除天数须大于停用天数，且最多为 3650 天", ErrInvalid)
	}
	return nil
}

// Only the server sets this cutoff. Enabling deletion must not sweep up
// machines that were already overdue while the rule was off.
func deletionStart(rule, previous ExpiryRule, now time.Time) *time.Time {
	if !rule.Enabled || rule.DeleteAfterDays == 0 {
		return nil
	}
	if previous.Enabled && previous.DeleteAfterDays > 0 && previous.DeleteFrom != nil {
		return previous.DeleteFrom
	}
	return &now
}

func sameSuspension(i Instance, expiry time.Time) bool {
	return i.State == "suspended" && i.ExpiryStatus == "applied" && i.BusyTask == "" &&
		i.ExpiresAt != nil && i.ExpiresAt.Equal(expiry) && i.ExpiryDeadline != nil && i.ExpiryDeadline.Equal(expiry)
}

func (s *Service) deletionDue(i Instance, rule ExpiryRule, now time.Time) bool {
	return !s.ExpiryGuard.BlockDelete && rule.DeleteAfterDays > 0 && rule.DeleteFrom != nil &&
		i.ExpiresAt != nil && !i.ExpiresAt.Before(*rule.DeleteFrom) && sameSuspension(i, *i.ExpiresAt) &&
		!now.Before(i.ExpiresAt.AddDate(0, 0, rule.DeleteAfterDays))
}
