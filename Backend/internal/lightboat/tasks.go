package lightboat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"openqz/internal/master"
)

// Submission is only attached to the intended top-level operation, never to
// its follow-up NAT rules or cleanup operations in the same context.
type Submission struct {
	Action, Key, Digest string
}

type TaskRecord struct {
	Task                 master.Task
	Action, Name, Digest string
	Config               map[string]any
	StartedAt            *time.Time
}

type submissionKey struct{}

var operations = map[string]string{
	"create_host": "create", "elastic_update": "update", "delete": "delete", "reset_os": "reinstall",
	"start": "start", "shutdown": "stop", "reboot": "restart", "lock": "lock", "unlock": "unlock", "renew": "unlock",
	"snapshot_add": "create_snapshot", "snapshot_del": "remove_snapshot", "snapshot_restore": "restore_snapshot",
	"backups_add": "create_backup", "backups_del": "remove_backup", "backups_restore": "restore_backup",
	"add_port_host": "rule_add", "remove_port_host": "rule_remove", "security_acl_add": "rule_add", "security_acl_del": "rule_remove",
	"reset_password": "password",
}

func SubmissionFor(ctx context.Context, operation string) (Submission, bool) {
	sub, ok := ctx.Value(submissionKey{}).(Submission)
	return sub, ok && operations[sub.Action] == operation
}

var requestPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func requestKey(f url.Values) (string, error) {
	key := f.Get("request_id")
	if !f.Has("request_id") {
		return "", nil
	}
	if !requestPattern.MatchString(key) {
		return "", invalid("request_id 须为 1 至 128 位字母、数字或 . _ : -")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key))), nil
}

func (s *Service) Execute(ctx context.Context, action string, f url.Values) (any, error) {
	if action == "task_info" {
		return s.taskInfo(ctx, f)
	}
	if operations[action] == "" {
		return s.execute(ctx, action, f)
	}
	if action == "create_host" {
		// Normalize before hashing so a retry can use either spelling.
		if err := normalizeCreateQuotas(f); err != nil {
			return nil, err
		}
	}
	key, err := requestKey(f)
	if err != nil {
		return nil, err
	}
	sub := Submission{Action: action, Key: key}
	if key != "" {
		sub.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(action+"\n"+f.Encode())))
		if data, e := s.replay(ctx, sub); !errors.Is(e, master.ErrNotFound) {
			return data, e
		}
	}
	data, err := s.execute(context.WithValue(ctx, submissionKey{}, sub), action, f)
	if key != "" && (err != nil || action == "reset_password") {
		// Concurrent admission can lose the unique-key race or the busy-instance lock.
		if replay, e := s.replay(ctx, sub); !errors.Is(e, master.ErrNotFound) {
			return replay, e
		}
	}
	return data, err
}

func (s *Service) replay(ctx context.Context, sub Submission) (any, error) {
	r, e := s.repo.LightboatTask(ctx, "", sub.Key)
	if e != nil {
		return nil, e
	}
	if r.Digest != sub.Digest || r.Action != sub.Action {
		return nil, fmt.Errorf("%w: request_id 已用于其他操作或参数", master.ErrConflict)
	}
	if r.Task.State == "pending" && r.Task.ManagedProvision && r.StartedAt != nil {
		r.Task.State = "running"
	}
	data, err := task(r.Task, nil)
	if r.Action == "create_host" {
		id := s.ids["instance"].public(r.Task.InstanceID)
		data = row{"host_id": id, "id": id, "host_name": r.Name, "task_id": number(r.Task.ID), "state": r.Task.State}
	}
	return data, err
}

func (s *Service) taskInfo(ctx context.Context, f url.Values) (any, error) {
	id := f.Get("task_id")
	key, err := requestKey(f)
	if err != nil {
		return nil, err
	}
	if (id == "" && key == "") || (f.Has("task_id") && !master.ValidBusinessID(id)) {
		return nil, invalid("请提供数字 task_id 或原 request_id")
	}
	r, err := s.repo.LightboatTask(ctx, id, key)
	if err != nil {
		return nil, err
	}
	t := r.Task
	host := s.ids["instance"].public(t.InstanceID)

	for _, field := range []string{"host_id", "hostid"} {
		if f.Has(field) && f.Get(field) != strconv.FormatInt(host, 10) {
			return nil, master.ErrNotFound
		}
	}
	out := row{"task_id": number(t.ID), "action": r.Action, "task_type": t.Action, "host_id": host, "host_name": r.Name, "state": t.State, "message": t.Message,
		"submitted_at": t.CreatedAt.UTC(), "started_at": nil, "updated_at": t.UpdatedAt.UTC(), "finished_at": nil, "failure_reason": "", "result": nil, "actual_config": nil}
	if r.StartedAt != nil {
		out["started_at"] = r.StartedAt.UTC()
	}
	if t.State == "succeeded" || t.State == "failed" {
		out["finished_at"] = t.UpdatedAt.UTC()
		if t.State == "failed" {
			out["failure_reason"] = t.Message
		}
		result := row{"success": t.State == "succeeded"}
		if t.Action == "delete" {
			result["deleted"] = t.State == "succeeded"
		}
		if t.RecoveryPointID != "" {
			result["recovery_point_id"] = number(t.RecoveryPointID)
		}
		out["result"] = result
		if r.Config != nil {
			out["actual_config"] = r.Config
		}
	} else if t.State == "pending" && t.ManagedProvision && r.StartedAt != nil {
		out["state"] = "running"
	}
	return out, nil
}
