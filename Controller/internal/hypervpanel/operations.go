package hypervpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

var operationSequence atomic.Int64

func nextOperationID() host.ID {
	for {
		previous := operationSequence.Load()
		next := max(time.Now().UnixMicro(), previous+1)
		if operationSequence.CompareAndSwap(previous, next) {
			return host.ID(next)
		}
	}
}

// Page IDs travel as decimal strings so JavaScript preserves enrolled identities.
func pageJSON(raw json.RawMessage) (json.RawMessage, error) {
	return convertPageJSON(raw, true)
}

func convertPageJSON(raw json.RawMessage, outgoing bool) (json.RawMessage, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	transformIDs(value, outgoing)
	if outgoing {
		domain.LocalizeStatus(value)
	}
	return json.Marshal(value)
}

func transformIDs(value any, outgoing bool) {
	switch data := value.(type) {
	case []any:
		for _, item := range data {
			transformIDs(item, outgoing)
		}
	case map[string]any:
		for key, item := range data {
			if key == "id" || strings.HasSuffix(key, "Id") || key == "ID" || strings.HasSuffix(key, "ID") {
				if outgoing {
					if number, ok := item.(json.Number); ok {
						data[key] = number.String()
					}
				} else if text, ok := item.(string); ok {
					if _, err := strconv.ParseInt(text, 10, 64); err == nil {
						data[key] = json.Number(text)
					}
				}
			}
			transformIDs(item, outgoing)
		}
	}
}

func (p *capabilityModule) pageOperation(ctx context.Context, name string, body json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Operation  string          `json:"operation"`
		InstanceID string          `json:"instanceId"`
		TaskID     string          `json:"taskId"`
		Params     json.RawMessage `json:"params"`
	}
	if err := hyperv.Decode(bytes.NewReader(body), &input); err != nil {
		return nil, err
	}
	if name == "operationStatus" {
		id, err := strconv.ParseInt(input.TaskID, 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("invalid operation identity")
		}
		raw, err := p.service.Execute(ctx, hyperv.Request{Action: "task.get", LookupTask: host.ID(id)})
		if err != nil {
			// Submission starts asynchronously and may still be acquiring its ledger row.
			if value, pending := p.running.Load(host.ID(id)); pending {
				if finished, ok := value.(operationResult); ok {
					if finished.err != nil {
						return json.Marshal(map[string]any{"state": "failed", "error": domain.Message(finished.err.Error())})
					}
					if len(finished.value) == 0 {
						finished.value = json.RawMessage("null")
					}
					return pageJSON(json.RawMessage(`{"state":"succeeded","result":` + string(finished.value) + `}`))
				}
				return json.RawMessage(`{"state":"running"}`), nil
			}
			return nil, err
		}
		return pageJSON(raw)
	}
	action, ok := p.actions[input.Operation]
	if !ok {
		return nil, errors.New("unknown operation")
	}
	var id int64
	var err error
	if input.InstanceID != "" {
		id, err = strconv.ParseInt(input.InstanceID, 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("invalid instance identity")
		}
	}
	if len(input.Params) == 0 {
		input.Params = json.RawMessage("{}")
	}
	var params map[string]any
	decoder := json.NewDecoder(bytes.NewReader(input.Params))
	decoder.UseNumber()
	if err := decoder.Decode(&params); err != nil || params == nil {
		return nil, errors.New("operation parameters must be an object")
	}
	transformIDs(params, false)
	rawParams, _ := json.Marshal(params)
	request := hyperv.Request{Action: action, InstanceID: host.ID(id), Params: rawParams}
	if name == "pageQuery" {
		raw, err := p.service.Execute(ctx, request)
		if err != nil {
			return nil, err
		}
		return pageJSON(raw)
	}
	if !slices.Contains([]string{"snapshot.create", "snapshot.restore", "snapshot.delete", "backup.create", "backup.verify", "backup.restore", "backup.delete", "power", "update", "instance.create", "instance.delete", "network.apply", "network.enabled", "disk.edit", "dvd", "boot", "guest.password", "nat.create", "nat.delete", "nat.rescue", "nat.normal", "web.create", "web.update", "web.delete"}, action) {
		return nil, errors.New("operation is read-only")
	}
	taskID := nextOperationID()
	request.TaskID = taskID
	if action == "instance.create" {
		request.InstanceID = nextOperationID()
		params["systemDiskId"] = nextOperationID()
		if value, ok := params["dataBytes"].(json.Number); ok && value != "0" {
			params["dataDiskId"] = nextOperationID()
		}
		if value, ok := params["networkId"].(json.Number); ok && value != "0" {
			params["attachmentId"] = nextOperationID()
		}
		request.Params, _ = json.Marshal(params)
	}
	if action == "snapshot.create" || action == "backup.create" || action == "nat.create" || action == "web.create" {
		params["id"] = nextOperationID()
		request.Params, _ = json.Marshal(params)
	}
	p.running.Store(taskID, struct{}{})
	go func() {
		life, cancel := context.WithTimeout(p.life, 4*time.Hour)
		defer cancel()
		result, err := p.service.Execute(life, request)
		// Keep a short-lived submission error when validation failed before the task row.
		p.running.Store(taskID, operationResult{result, err})
		time.AfterFunc(time.Minute, func() { p.running.Delete(taskID) })
	}()
	return json.Marshal(map[string]any{"taskId": strconv.FormatInt(int64(taskID), 10), "state": "running"})
}

type operationResult struct {
	value json.RawMessage
	err   error
}
