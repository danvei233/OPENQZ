package master

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type networkRuleReapplyRepository interface {
	networkRuleRepository
	BeginNetworkRuleReapply(context.Context, Instance, NetworkRuleReapplyPlan) error
	NetworkRuleReapplyPlan(context.Context, string) (NetworkRuleReapplyPlan, error)
	AdvanceNetworkRuleReapply(context.Context, string) error
	FinishNetworkRuleReapply(context.Context, Task, bool, string, time.Time) error
	RecordNetworkRuleReapplyError(context.Context, string, string, string) error
}

type NetworkRuleReapplyResult struct {
	InstanceID string `json:"instanceId"`
	RuleID     string `json:"ruleId"`
	Task       *Task  `json:"task,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ReapplyInstanceNetworkRule performs a recorded remove/add sequence. A rule
// whose destination add was rejected can resume directly from the add step.
func (s *Service) ReapplyInstanceNetworkRule(ctx context.Context, principal Principal, id, ruleID, sourcePort string) (Task, error) {
	if principal.Kind != "admin" {
		return Task{}, ErrForbidden
	}
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return Task{}, err
	}
	if instance.BusyTask != "" || instance.ExpiryStatus != "" || (instance.State != "running" && instance.State != "stopped") {
		return Task{}, ErrConflict
	}
	repository, ok := s.repo.(networkRuleReapplyRepository)
	if !ok {
		return Task{}, ErrConflict
	}
	if _, ok := s.node.(NetworkRuleClient); !ok {
		return Task{}, ErrConflict
	}
	rule, err := repository.NetworkRule(ctx, instance.ID, ruleID)
	if err != nil {
		return Task{}, err
	}
	if rule.State != "ready" && rule.State != "needs_reapply" && rule.State != "reapply_failed" && rule.State != "inactive" {
		return Task{}, ErrConflict
	}
	target, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	if rule.NodeID == "" {
		rule.NodeID, rule.Location = target.ID, NetworkRuleLocation(target)
	}
	definition := rule.Rule
	if sourcePort != "" {
		if rule.Rule.Kind != "port" {
			return Task{}, ErrInvalid
		}
		definition.SourcePort = sourcePort
	}
	if definition.Kind == "port" {
		target, err = s.portNode(ctx, target, instance)
		if err != nil {
			return Task{}, err
		}
		if rule.NodeID == target.ID && rule.Rule.SourcePort == definition.SourcePort && rule.State != "inactive" {
			target.occupiedPorts = nil // Removing our own mapping before replay.
		}
	}
	if err := validateNetworkRule(target, instance, &definition); err != nil {
		_ = repository.RecordNetworkRuleReapplyError(ctx, instance.ID, rule.ID, err.Error())
		return Task{}, err
	}
	// Existing rules retain their explicitly assigned address when the primary
	// IP changes. IP removal checks their references in the same transaction.
	if definition.Kind == "port" || definition.Kind == "domain" {
		definition.DestinationIP = rule.Rule.DestinationIP
	}
	now := s.Now().UTC()
	taskID, err := s.nextID(ctx)
	if err != nil {
		return Task{}, err
	}
	task := Task{ID: taskID, InstanceID: instance.ID, Action: "rule_reapply", State: "pending", PreviousState: instance.State, CreatedAt: now, UpdatedAt: now}
	phase := "remove"
	if rule.State == "inactive" {
		phase = "add"
	}
	location := networkRuleDispatchLocation(target, rule.Rule.Kind)
	if rule.Location.LegacyPort && rule.NodeID == target.ID && target.Type == "kvm" {
		location.LegacyPortPreviousURL = rule.Location.LegacyPortPreviousURL
	} else if rule.Rule.Kind == "port" && rule.NodeID != target.ID {
		definition.LegacyPublicAddress = ""
	}
	plan := NetworkRuleReapplyPlan{Task: task, Source: rule, SourceLocation: rule.Location, Target: location, TargetRule: definition, Phase: phase}
	if rule.TaskID != "" {
		previous, err := s.repo.Task(ctx, rule.TaskID)
		if err != nil {
			return Task{}, err
		}
		if previous.InstanceID != instance.ID || previous.State != "failed" || (previous.Action != "rule_add" && previous.Action != "rule_remove" && previous.Action != "rule_reapply") {
			return Task{}, ErrConflict
		}
		if previous.Action == "rule_reapply" {
			recorded, err := repository.NetworkRuleReapplyPlan(ctx, previous.ID)
			if err != nil {
				return Task{}, err
			}
			if recorded.Source.ID != rule.ID || recorded.Target.NodeID != target.ID || (recorded.Phase != "remove" && recorded.Phase != "add") {
				return Task{}, ErrConflict
			}
			if sourcePort != "" && sourcePort != rule.Rule.SourcePort && sourcePort != recorded.TargetRule.SourcePort {
				return Task{}, fmt.Errorf("%w: 请先完成原目标端口的重新下发", ErrConflict)
			}
			// Retain both endpoints and the last confirmed phase across a timeout.
			plan = recorded
			plan.Task = task
			plan.Source.State, plan.Source.TaskID = rule.State, rule.TaskID
		}
	}
	if err := repository.BeginNetworkRuleReapply(ctx, instance, plan); err != nil {
		_ = repository.RecordNetworkRuleReapplyError(ctx, instance.ID, rule.ID, err.Error())
		return Task{}, err
	}
	return s.executeNetworkRuleReapply(ctx, plan, instance)
}

func (s *Service) executeNetworkRuleReapply(ctx context.Context, plan NetworkRuleReapplyPlan, instance Instance) (Task, error) {
	repository := s.repo.(networkRuleReapplyRepository)
	client, ok := s.node.(NetworkRuleClient)
	if !ok {
		return Task{}, ErrConflict
	}
	dispatchCtx, stopDispatch := context.WithTimeout(context.WithoutCancel(ctx), 70*time.Second)
	defer stopDispatch()
	if plan.Phase == "remove" {
		source, err := s.repo.Node(dispatchCtx, plan.Source.NodeID)
		if err != nil {
			return s.finishNetworkRuleReapply(ctx, plan, false, "源规则节点读取失败", err)
		}
		source = plan.SourceLocation.Apply(source)
		plan.Source.Rule.ControllerRuleID = plan.Source.ID
		plan.Source.Rule.ControllerTaskID = plan.Task.ID
		if plan.Source.Rule.Kind == "port" {
			defer s.invalidatePorts(source, instance)
		}
		err = client.ApplyNetworkRule(dispatchCtx, source, instance, plan.Source.Rule, false)
		if err != nil {
			return s.finishNetworkRuleReapply(ctx, plan, false, "移除原规则", err)
		}
		persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = repository.AdvanceNetworkRuleReapply(persist, plan.Task.ID)
		stop()
		if err != nil {
			persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = s.repo.Unknown(persist, plan.Task.ID, "原规则已移除，步骤登记失败", s.Now().UTC())
			stop()
			return Task{}, err
		}
		plan.Phase = "add"
	}
	target, err := s.repo.Node(dispatchCtx, plan.Target.NodeID)
	if err != nil {
		return s.finishNetworkRuleReapply(ctx, plan, false, "目标规则节点读取失败", err)
	}
	target = plan.Target.Apply(target)
	plan.TargetRule.ControllerRuleID = plan.Source.ID
	plan.TargetRule.ControllerTaskID = plan.Task.ID
	if plan.TargetRule.Kind == "port" {
		defer s.invalidatePorts(target, instance)
	}
	err = client.ApplyNetworkRule(dispatchCtx, target, instance, plan.TargetRule, true)
	if err != nil {
		return s.finishNetworkRuleReapply(ctx, plan, false, "下发目标规则", err)
	}
	return s.finishNetworkRuleReapply(ctx, plan, true, "", nil)
}

func (s *Service) finishNetworkRuleReapply(ctx context.Context, plan NetworkRuleReapplyPlan, success bool, step string, nodeErr error) (Task, error) {
	repository := s.repo.(networkRuleReapplyRepository)
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	message := ""
	if nodeErr != nil {
		message = nodeTaskDiagnostic(step+"失败", nodeErr)
		var rejected interface{ Rejected() bool }
		if !errors.Is(nodeErr, ErrInvalid) && !errors.Is(nodeErr, ErrNotFound) && !(errors.As(nodeErr, &rejected) && rejected.Rejected()) {
			message = nodeTaskDiagnostic(step+"结果待确认", nodeErr)
			if err := s.repo.Unknown(persist, plan.Task.ID, message, s.Now().UTC()); err != nil {
				return Task{}, err
			}
			return s.repo.Task(persist, plan.Task.ID)
		}
	}
	if err := repository.FinishNetworkRuleReapply(persist, plan.Task, success, message, s.Now().UTC()); err != nil {
		_ = s.repo.Unknown(persist, plan.Task.ID, "节点已返回结果，规则状态登记失败", s.Now().UTC())
		return Task{}, err
	}
	return s.repo.Task(persist, plan.Task.ID)
}

func (s *Service) reapplyMigratedNetworkRules(ctx context.Context, id string) error {
	repository, ok := s.repo.(networkRuleRepository)
	if !ok {
		return nil
	}
	rules, err := repository.NetworkRules(ctx, id)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.State != "needs_reapply" && rule.State != "inactive" {
			continue
		}
		// Every rule has its own task and result. One failed rule leaves the
		// other rules eligible for a later per-node retry.
		_, _ = s.ReapplyInstanceNetworkRule(ctx, Principal{Kind: "admin"}, id, rule.ID, "")
	}
	return nil
}

func (s *Service) ReapplyNodeNetworkRules(ctx context.Context, principal Principal, nodeID string) ([]NetworkRuleReapplyResult, error) {
	if principal.Kind != "admin" {
		return nil, ErrForbidden
	}
	if _, err := s.repo.Node(ctx, nodeID); err != nil {
		return nil, err
	}
	repository, ok := s.repo.(networkRuleRepository)
	if !ok {
		return nil, ErrConflict
	}
	instances, err := s.repo.Instances(ctx, principal)
	if err != nil {
		return nil, err
	}
	results := make([]NetworkRuleReapplyResult, 0)
	for _, instance := range instances {
		if instance.NodeID != nodeID {
			continue
		}
		rules, err := repository.NetworkRules(ctx, instance.ID)
		if err != nil {
			return results, err
		}
		for _, rule := range rules {
			if rule.Rule.Kind != "port" && rule.State == "ready" {
				continue
			}
			result := NetworkRuleReapplyResult{InstanceID: instance.ID, RuleID: rule.ID}
			task, err := s.ReapplyInstanceNetworkRule(ctx, principal, instance.ID, rule.ID, "")
			if err != nil {
				result.Error = fmt.Sprint(err)
			} else {
				result.Task = &task
			}
			results = append(results, result)
		}
	}
	return results, nil
}
