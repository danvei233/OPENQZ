package master

import (
	"context"
	"fmt"
	"time"

	"openqz/domain"
)

type operationConflict struct{ code, message string }

func (e operationConflict) Error() string     { return e.message }
func (e operationConflict) ErrorCode() string { return e.code }
func (e operationConflict) Unwrap() error     { return ErrConflict }

func conflict(code, format string, args ...any) error {
	return operationConflict{code, fmt.Sprintf(format, args...)}
}

func expiredOperation(op string, at time.Time) error {
	return conflict("INSTANCE_EXPIRED", "%s受限：实例已于 %s（北京时间）到期，请续期后重试。", op, at.In(time.FixedZone("UTC+8", 8*3600)).Format(time.DateTime))
}

func notRunning(op, state string) error {
	hint := "请查看任务记录，待实例运行后重试"
	switch state {
	case "stopped":
		hint = "请先开机"
	case "locked":
		hint = "请联系管理员解锁"
	case "":
		state = "状态未知"
		hint = "请刷新实例状态后重试"
	}
	return conflict("INSTANCE_NOT_RUNNING", "%s受限：实例%s，%s。", op, instanceStateName(state), hint)
}

func (s *Service) instanceOperationConflict(ctx context.Context, instance Instance) error {
	if instance.BusyTask != "" {
		task, err := s.repo.Task(ctx, instance.BusyTask)
		if err != nil {
			return conflict("INSTANCE_BUSY", "实例有进行中的任务 %s，请查看任务记录", instance.BusyTask)
		}
		if task.Message != "" {
			return conflict("INSTANCE_BUSY", "任务 %s（%s，%s）尚未结束：%s。请查看任务记录及节点状态", task.ID, domain.OperationName(task.Action), domain.TaskState(task.State), domain.Message(task.Message))
		}
		return conflict("INSTANCE_BUSY", "任务 %s（%s，%s）尚未结束，请等待任务完成或查看任务记录", task.ID, domain.OperationName(task.Action), domain.TaskState(task.State))
	}
	if instance.ExpiryStatus != "" {
		switch instance.ExpiryStatus {
		case "applied":
			return conflict("EXPIRY_POLICY_ACTIVE", "实例已执行到期策略，请核对续期和策略解除状态。")
		case "failed":
			return conflict("EXPIRY_POLICY_ACTIVE", "实例到期策略执行失败，请联系管理员查看任务记录。")
		case "restoring":
			return conflict("EXPIRY_POLICY_ACTIVE", "实例正在解除到期策略，请等待恢复完成后重试。")
		default:
			return conflict("EXPIRY_POLICY_ACTIVE", "实例到期策略状态：%s，请查看到期策略和任务记录。", domain.TaskState(instance.ExpiryStatus))
		}
	}
	return nil
}

func instanceStateName(state string) string {
	switch state {
	case "creating", "provisioning":
		return "创建中"
	case "recreating":
		return "重建中"
	case "reinstalling":
		return "重装系统中"
	case "reinstall_failed":
		return "重装系统失败"
	case "failed":
		return "创建失败"
	case "deleting":
		return "删除中"
	case "locked":
		return "已锁定"
	case "running":
		return "运行中"
	case "stopped":
		return "已关机"
	case "migrating":
		return "迁移中"
	case "migration_failed":
		return "迁移失败"
	case "suspended":
		return "已停用"
	default:
		return state
	}
}
