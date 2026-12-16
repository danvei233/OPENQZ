package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"openqz/domain"
	"openqz/internal/master"
)

// Only OpenQZ business references use JSON numbers. Addresses, boot image
// filenames, credentials, and raw responses from nodes keep their own format.
var businessKeys = map[string]string{
	"id": "", "adminId": "admin", "instanceId": "instance", "customerId": "customer",
	"nodeId": "node", "sourceNodeId": "node", "targetNodeId": "node",
	"areaId": "areas", "area_id": "areas", "lineId": "lines", "line_id": "lines",
	"poolId": "ip-pools", "ip_pool_id": "ip-pools", "imageId": "images",
	"taskId": "task", "pendingTask": "task", "ruleId": "rule",
	"recoveryPointId": "recovery", "primaryResourceId": "public-ips", "resourceId": "public-ips",
}

var businessListKeys = map[string]string{"imageIds": "images", "roleIds": "role"}

func transformIDs(data any, convert func(string, any) (any, error)) error {
	switch data := data.(type) {
	case map[string]any:
		for key, value := range data {
			if kind, ok := businessKeys[key]; ok {
				next, err := convert(kind, value)
				if err != nil {
					return err
				}
				data[key] = next
			} else if kind, ok := businessListKeys[key]; ok {
				if entries, ok := value.([]any); ok {
					for i, entry := range entries {
						next, err := convert(kind, entry)
						if err != nil {
							return err
						}
						entries[i] = next
					}
				}
			} else if err := transformIDs(value, convert); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range data {
			if err := transformIDs(child, convert); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeBusinessJSON(c *gin.Context, status int, value any) {
	raw, err := json.Marshal(value)
	if err == nil {
		var data any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		err = decoder.Decode(&data)
		if err == nil {
			err = transformIDs(data, func(_ string, value any) (any, error) {
				if id, ok := value.(string); ok {
					if id == "" || id == "0" {
						return nil, nil
					}
					if master.ValidBusinessID(id) {
						return json.Number(id), nil
					}
				}
				return value, nil
			})
		}
		if err == nil {
			switch value.(type) {
			case master.Task, []master.Task, []master.NetworkRuleReapplyResult:
				localizeFeedback(data)
			}
			c.JSON(status, data)
			return
		}
	}
	_ = c.Error(err)
	apiFailure(c, http.StatusInternalServerError, "RESOURCE_ENCODING_FAILED", "无法读取资源数据")
}

// Only walk task and rule envelopes. Customer notes, credentials, user-supplied
// settings and other business data must remain byte-for-byte intact.
func localizeFeedback(data any) {
	switch v := data.(type) {
	case []any:
		for _, item := range v {
			localizeFeedback(item)
		}
	case map[string]any:
		for _, field := range []string{"error", "message"} {
			if text, ok := v[field].(string); ok && text != "" && v["state"] != "succeeded" {
				v[field] = domain.Message(text)
			}
		}
		localizeFeedback(v["task"])
	}
}

func (s *Server) bindBusinessJSON(c *gin.Context, target any) bool {
	var data any
	decoder := json.NewDecoder(c.Request.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		bindingFailure(c, target, err)
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		apiFailure(c, 400, "INVALID_JSON", "请仅提交一份 JSON 数据，移除末尾多余的内容。")
		return false
	}
	err := transformIDs(data, func(kind string, value any) (any, error) {
		if kind == "" {
			return value, nil
		}
		switch id := value.(type) {
		case nil:
			return "", nil
		case json.Number:
			if !master.ValidBusinessID(id.String()) {
				return nil, master.ErrInvalid
			}
			return id.String(), nil
		case string:
			return s.service.ResolveID(c.Request.Context(), kind, id)
		default:
			return nil, master.ErrInvalid
		}
	})
	if err != nil {
		writeError(c, err)
		return false
	}
	raw, err := json.Marshal(data)
	if err == nil {
		err = binding.JSON.BindBody(raw, target)
	}
	if err != nil {
		bindingFailure(c, target, err)
		return false
	}
	return true
}

func (s *Server) resolveBusinessParams(c *gin.Context) {
	path := strings.TrimPrefix(strings.TrimPrefix(c.FullPath(), "/api/v1/admin"), "/api/v1/portal")
	group, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	kind := ""
	switch group {
	case "instances":
		kind = "instance"
	case "nodes":
		kind = "node"
	case "customers":
		kind = "customer"
	case "roles":
		kind = "role"
	case "resources":
		kind = c.Param("kind")
	}
	for i, param := range c.Params {
		targetKind := kind
		switch param.Key {
		case "username":
			if group != "admins" {
				continue
			}
			archived := strings.HasSuffix(path, "/restore") || strings.HasSuffix(path, "/purge")
			username, err := s.service.AdminUsername(c.Request.Context(), param.Value, archived)
			if err != nil {
				writeError(c, err)
				c.Abort()
				return
			}
			c.Params[i].Value = username
			continue
		case "taskId":
			targetKind = "task"
		case "ruleId":
			targetKind = "rule"
		case "pointId":
			targetKind = "recovery"
		case "id":
		default:
			continue
		}
		if targetKind == "" {
			continue
		}
		id, err := s.service.ResolveID(c.Request.Context(), targetKind, param.Value)
		if err != nil {
			writeError(c, err)
			c.Abort()
			return
		}
		c.Params[i].Value = id
	}
	c.Next()
}
