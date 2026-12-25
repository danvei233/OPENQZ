package hostwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// Operation uses the business ID enrolled on the host. The host resolves native
// VM, NIC, disk and checkpoint references from its persistent identity ledger.
type Operation struct {
	Action       string          `json:"action"`
	InstanceID   int64           `json:"instanceId,omitempty"`
	TaskID       int64           `json:"taskId,omitempty"`
	LookupTaskID int64           `json:"lookupTaskId,omitempty"`
	Params       json.RawMessage `json:"params,omitempty"`
}

type Outcome struct {
	State  string          `json:"state"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type Action struct {
	Mutation bool
	Host     bool
	Timeout  time.Duration
}

func ActionInfo(name string) (Action, error) {
	a := Action{Timeout: 45 * time.Second}
	switch name {
	case "panel.request", "console.tunnel", "host", "capacity", "list", "media.list", "capabilities", "task.get", "storage.pools", "instance.records", "network.catalog", "nat.ports":
		a.Host = true
	case "web.list", "thumbnail", "guest.terminal", "get", "network.get", "storage.list", "probe", "guest.status", "guest.failover.get", "nat.list", "snapshot.list", "backup.list":
	case "power", "snapshot.create", "snapshot.restore", "snapshot.delete", "web.update":
		a.Mutation, a.Timeout = true, 5*time.Minute
	case "instance.create", "instance.delete", "backup.create", "backup.verify", "backup.restore", "disk.reinstall":
		a.Mutation, a.Timeout = true, 4*time.Hour
	case "firewall.create", "firewall.delete", "web.create", "web.delete", "nat.rescue", "nat.normal":
		a.Mutation, a.Timeout = true, 90*time.Second
	case "guest.grow-root", "guest.activate-data", "guest.failover.set":
		a.Mutation, a.Timeout = true, 5*time.Minute
	case "sync-time", "update", "dvd", "boot", "disk.edit", "backup.delete", "network.apply", "network.enabled", "guest.password", "nat.create", "nat.update", "nat.delete":
		a.Mutation = true
	default:
		return Action{}, errors.New("unknown host action " + name)
	}
	return a, nil
}

func (o *Operation) Validate() (Action, error) {
	a, err := ActionInfo(o.Action)
	if err != nil {
		return a, err
	}
	if o.InstanceID < 0 || o.TaskID < 0 || o.LookupTaskID < 0 ||
		(a.Host && o.InstanceID != 0) || (!a.Host && o.InstanceID == 0) {
		return a, errors.New("action has an invalid instance identity")
	}
	if (o.Action == "task.get") != (o.LookupTaskID > 0) {
		return a, errors.New("task.get requires lookupTaskId")
	}
	if !a.Mutation && o.TaskID != 0 {
		return a, errors.New("query accepts no taskId")
	}
	if len(o.Params) == 0 || bytes.Equal(o.Params, []byte("null")) {
		o.Params = json.RawMessage("{}")
	}
	maxParams := 64 << 10
	if o.Action == "panel.request" {
		maxParams = 256 << 10
	}
	if len(o.Params) > maxParams {
		return a, errors.New("operation params exceed 64 KiB")
	}
	var value map[string]any
	d := json.NewDecoder(bytes.NewReader(o.Params))
	d.UseNumber()
	if err := d.Decode(&value); err != nil || value == nil {
		return a, errors.New("operation params must be a JSON object")
	}
	if d.Decode(new(any)) != io.EOF {
		return a, errors.New("operation params must contain exactly one JSON object")
	}
	// Marshal in key order to keep retries byte-for-byte stable.
	o.Params, err = json.Marshal(value)
	return a, err
}

func (o Outcome) Valid() bool {
	switch o.State {
	case "succeeded":
		return o.Error == "" && len(o.Result) > 0 && json.Valid(o.Result)
	case "failed", "busy":
		return o.Error != "" && len(o.Result) == 0
	}
	return false
}
