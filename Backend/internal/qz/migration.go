package qz

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"openqz/internal/master"
)

func (c *Client) Migrate(ctx context.Context, source, target master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	if source.Type != "hyperv" || target.Type != "hyperv" || source.APIKey == "" || target.APIKey == "" {
		return master.NodeResult{}, notSent("invalid Hyper-V migration nodes", "迁移节点配置无效")
	}
	sourceURL, err := url.Parse(source.URL)
	if err != nil || sourceURL.Hostname() == "" {
		return master.NodeResult{}, notSent("invalid source node address", "迁移源节点地址无效")
	}
	port := sourceURL.Port()
	if port == "" {
		port = "8000"
	}
	address := strings.TrimSpace(fmt.Sprint(value(source.Options, "migrate_node", "")))
	if address == "" {
		address = net.JoinHostPort(sourceURL.Hostname(), port)
	} else if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, port)
	}
	path := "/api/qzcloud/CreateHyperVTask"
	envelope := map[string]any{"data": map[string]any{"vm_name": instance.Name}, "action": "export_zip", "callback_param": op.TaskID, "state": "1"}
	if _, err := c.post(ctx, source, path, envelope, op.Password); err != nil {
		return master.NodeResult{}, err
	}
	op.Action = "create"
	payload := hyperVTask(instance, target.Options, op)
	payload["migrate_node"] = address
	payload["switch1"] = value(target.Options, "switch1", "")
	if truth(value(instance.Network, "is_nat", false)) {
		payload["switch1"] = value(target.Options, "switch3", "vmbr2")
	}
	payload["switch2"] = value(target.Options, "switch2", "")
	envelope = map[string]any{
		"data": payload, "action": "migrate", "callback_param": op.TaskID, "state": "1",
		"callback_api": c.callbackURL + CallbackPath,
	}
	if _, err := c.post(ctx, target, path, envelope, op.Password); err != nil {
		return master.NodeResult{}, partialMigrationError{cause: err}
	}
	return master.NodeResult{Pending: true}, nil
}

type partialMigrationError struct{ cause error }

func (e partialMigrationError) Error() string {
	return "source accepted migration export; destination: " + e.cause.Error()
}

func (e partialMigrationError) NodeDiagnostic() string {
	var detail interface{ NodeDiagnostic() string }
	if errors.As(e.cause, &detail) {
		return "源节点已接收导出，目标节点：" + detail.NodeDiagnostic()
	}
	return "源节点已接收导出，目标节点状态未确认"
}

func (c *Client) CancelMigration(ctx context.Context, source, target master.Node, instance master.Instance, taskID string) error {
	payload := map[string]any{"taskid": taskID, "vm_name": instance.Name}
	var result error
	for _, node := range []master.Node{source, target} {
		requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := c.post(requestCtx, node, "/api/qzcloud/cancellationMigrate", payload, "")
		cancel()
		result = errors.Join(result, err)
	}
	return result
}
