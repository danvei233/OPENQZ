package master

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (s *Service) SetRecoveryPointLimits(ctx context.Context, instanceID string, snapshots, backups int, reinstalls *int) error {
	if snapshots < 0 || snapshots > 1000 || backups < 0 || backups > 1000 || (reinstalls != nil && (*reinstalls < 0 || *reinstalls > 1000)) {
		return ErrInvalid
	}
	return s.repo.SetRecoveryPointLimits(ctx, instanceID, snapshots, backups, reinstalls)
}

func (s *Service) RecoveryPoints(ctx context.Context, p Principal, instanceID, kind string) ([]RecoveryPoint, error) {
	if kind != "snapshot" && kind != "backup" {
		return nil, ErrInvalid
	}
	instance, err := s.Get(ctx, p, instanceID)
	if err != nil {
		return nil, err
	}
	return s.repo.RecoveryPoints(ctx, instance.ID, kind)
}

func (s *Service) ManageRecoveryPoint(ctx context.Context, p Principal, instanceID, kind, action, pointID string) (Task, error) {
	if (kind != "snapshot" && kind != "backup") || (action != "create" && action != "restore" && action != "remove") {
		return Task{}, ErrInvalid
	}
	instance, err := s.Get(ctx, p, instanceID)
	if err != nil {
		return Task{}, err
	}
	if err := s.instanceOperationConflict(ctx, instance); err != nil {
		return Task{}, err
	}
	if instance.State != "running" && instance.State != "stopped" {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，快照和备份操作需要实例处于运行中或关机状态", ErrConflict, instanceStateName(instance.State))
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	op := Operation{Action: action + "_" + kind}
	if action == "create" {
		op.RecoveryPointID, err = s.nextID(ctx)
		if err != nil {
			return Task{}, err
		}
		prefix := "hot"
		if kind == "backup" {
			prefix = "bak"
		}
		op.RecoveryPointName = prefix + randomID()
	} else {
		point, err := s.repo.RecoveryPoint(ctx, instanceID, kind, pointID)
		if err != nil {
			return Task{}, err
		}
		if point.State == "failed" && kind == "backup" && action == "remove" {
			// A failed export has no trusted storage handle. Discard only its local record.
			op.RecoveryPointID, op.RecoveryPointName = point.ID, point.Name
			op.DiscardFailedBackup = true
			return s.dispatch(ctx, p, node, instance, op, false)
		}
		if point.State != "ready" {
			return Task{}, fmt.Errorf("%w: 恢复点 %s 当前状态为%s，请待操作完成后重试", ErrConflict, point.ID, point.State)
		}
		if point.SourceNodeID == "" {
			return Task{}, fmt.Errorf("%w: 此恢复点的来源信息缺失，请先通过数据转换核实原节点及备份目录", ErrConflict)
		} else {
			if point.SourceNodeID != instance.NodeID && (action == "restore" || kind == "snapshot") {
				return Task{}, fmt.Errorf("%w: 恢复点保存在原节点 %s（%s），当前实例已迁移，请先将恢复点转换到当前节点", ErrConflict, point.SourceNodeName, point.SourceNodeID)
			}
			node, err = s.repo.Node(ctx, point.SourceNodeID)
			if err != nil {
				return Task{}, fmt.Errorf("%w: 请检查恢复点来源节点 %s（%s）", ErrConflict, point.SourceNodeName, point.SourceNodeID)
			}
			if kind == "backup" {
				options := make(map[string]any, len(node.Options)+1)
				maps.Copy(options, node.Options)
				node.Options = options
				node.Options["backup_path"] = point.SourcePath
			}
		}
		if action == "restore" && kind == "snapshot" {
			host, _, e := ControllerIDs(node, instance)
			if e != nil {
				return Task{}, e
			}
			if host > 0 {
				probe, cancel := context.WithTimeout(ctx, 5*time.Second)
				observed, e := s.node.Execute(probe, node, instance, Operation{Action: "state"})
				cancel()
				if e != nil || observed.Pending {
					return Task{}, fmt.Errorf("%w: 无法确认云主机关机状态，请稍后再试", ErrConflict)
				}
				if observed.State != "stopped" {
					return Task{}, fmt.Errorf("%w: 恢复快照前请先关闭云主机，待关机完成后再提交", ErrConflict)
				}
			}
		}
		op.RecoveryPointID, op.RecoveryPointName = point.ID, point.Name
	}
	return s.dispatch(ctx, p, node, instance, op, false)
}

func (s *Service) LabelRecoveryPoint(ctx context.Context, p Principal, instanceID, kind, pointID, label string) error {
	label = strings.TrimSpace(label)
	if (kind != "backup" && kind != "snapshot") || label == "" || utf8.RuneCountInString(label) > 80 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: 请指定快照或备份，名称须为 1 到 80 个字符并去掉控制字符", ErrInvalid)
	}
	instance, err := s.Get(ctx, p, instanceID)
	if err != nil {
		return err
	}
	point, err := s.repo.RecoveryPoint(ctx, instance.ID, kind, pointID)
	if err != nil {
		return err
	}
	if point.State != "ready" {
		return conflict("RECOVERY_POINT_NOT_READY", "恢复点 %s 尚未就绪，请查看任务记录后再修改名称。", point.ID)
	}
	if point.Label == label {
		return nil
	}
	return s.repo.SetRecoveryLabel(ctx, point, label)
}
