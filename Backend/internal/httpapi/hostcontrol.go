package httpapi

import (
	"bytes"
	"context"
	"encoding/json"

	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
)

func (s *Server) controllerRoutes(router *gin.Engine, admin *gin.RouterGroup) {
	control, hub := s.config.HostControl, s.config.HostHub
	if control == nil || hub == nil {
		return
	}
	router.POST(hostwire.Enrollment, func(c *gin.Context) {
		var input hostwire.Offer
		if !readHostInput(c, &input) {
			return
		}
		ip, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
		v, err := control.Offer(c.Request.Context(), ip, input)
		hostReply(c, http.StatusCreated, v, err)
	})
	router.POST(hostwire.Proof, func(c *gin.Context) {
		var input struct {
			Token     string `json:"token"`
			Signature string `json:"signature"`
		}
		if readHostInput(c, &input) {
			v, err := control.Proof(c.Request.Context(), input.Token, input.Signature)
			hostReply(c, http.StatusOK, v, err)
		}
	})
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}
	connections := make(chan struct{}, 512)
	router.GET(hostwire.Channel, func(c *gin.Context) {
		select {
		case connections <- struct{}{}:
			defer func() { <-connections }()
		default:
			hostReply(c, 0, nil, hostcontrol.ErrLimit)
			return
		}
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err == nil {
			conn.SetReadLimit(hostwire.MaxMessage)
			_ = hub.Serve(c.Request.Context(), &hostSocket{conn: conn})
		}
	})
	router.Any("/host-console/:host/*path", s.proxyPanel)
	s.certificateRoutes(admin)
	admin.POST("/managed-hosts/:host/console-session", s.createPanelSession)
	admin.POST("/managed-hosts/:host/machines/:machine/remote/:kind", s.launchNodeRemote)
	admin.GET("/managed-hosts", func(c *gin.Context) {
		list, err := control.Hosts(c.Request.Context())
		for i := range list {
			list[i].Online = hub.Online(list[i].ID)
		}
		hostReply(c, http.StatusOK, list, err)
	})
	admin.POST("/managed-hosts/pair", func(c *gin.Context) {
		var input struct {
			Code   string `json:"code"`
			AreaID int64  `json:"areaId"`
			LineID int64  `json:"lineId"`
			NodeID int64  `json:"nodeId"`
		}
		if readHostInput(c, &input) {
			p, err := control.ClaimAt(c.Request.Context(), getPrincipal(c).ID, input.Code, input.AreaID, input.LineID, input.NodeID)
			hostReply(c, http.StatusAccepted, p, err)
		}
	})
	admin.GET("/managed-hosts/pair/:pairing", func(c *gin.Context) {
		if id, ok := hostParam(c, "pairing"); ok {
			v, err := control.Status(c.Request.Context(), id)
			hostReply(c, http.StatusOK, struct {
				hostwire.Claim
				Online bool `json:"online"`
			}{v, v.HostID > 0 && hub.Online(v.HostID)}, err)
		}
	})
	admin.PUT("/managed-hosts/:host/name", func(c *gin.Context) {
		var input struct {
			Name *string `json:"name"`
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			if input.Name == nil {
				hostReply(c, 0, nil, domain.ErrInvalid)
				return
			}
			hostReply(c, http.StatusNoContent, nil, control.Rename(c.Request.Context(), id, *input.Name))
		}
	})
	admin.PUT("/managed-hosts/:host/placement", func(c *gin.Context) {
		var input struct {
			AreaID int64 `json:"areaId"`
			LineID int64 `json:"lineId"`
			NodeID int64 `json:"nodeId"`
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			hostReply(c, http.StatusNoContent, nil, control.Placement(c.Request.Context(), id, input.AreaID, input.LineID, input.NodeID))
		}
	})
	admin.DELETE("/managed-hosts/:host", func(c *gin.Context) {
		if id, ok := hostParam(c, "host"); ok {
			err := control.Revoke(c.Request.Context(), id)
			if err == nil {
				hub.Kick(id)
			}
			hostReply(c, http.StatusNoContent, nil, err)
		}
	})
	admin.GET("/managed-hosts/:host/templates", func(c *gin.Context) {
		id, ok := hostParam(c, "host")
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
		defer cancel()
		hosts, err := control.Hosts(ctx)
		if err != nil {
			writeError(c, err)
			return
		}
		for _, host := range hosts {
			if host.ID != id {
				continue
			}
			items, err := s.service.ManagedTemplates(ctx, id, host.Platform, "")
			if err != nil {
				writeError(c, err)
				return
			}
			c.Header("Cache-Control", "no-store")
			c.JSON(http.StatusOK, items)
			return
		}
		c.AbortWithStatus(http.StatusNotFound)
	})
	admin.GET("/managed-hosts/:host/availability", func(c *gin.Context) {
		if id, ok := hostParam(c, "host"); ok {
			v, err := hub.Availability(c.Request.Context(), id)
			hostReply(c, http.StatusOK, v, err)
		}
	})
	admin.GET("/managed-hosts/:host/sample", func(c *gin.Context) {
		if id, ok := hostParam(c, "host"); ok {
			v, err := hub.Sample(c.Request.Context(), id, false)
			hostReply(c, http.StatusOK, gin.H{"sample": v}, err)
		}
	})
	admin.POST("/managed-hosts/:host/sample", func(c *gin.Context) {
		if id, ok := hostParam(c, "host"); ok {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
			defer cancel()
			v, err := hub.Sample(ctx, id, true)
			hostReply(c, http.StatusOK, gin.H{"sample": v}, err)
		}
	})
	admin.POST("/managed-hosts/:host/query", func(c *gin.Context) {
		var input hostwire.Operation
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			if input.Action == "guest.terminal" {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
			defer cancel()
			v, err := hub.Query(ctx, id, input)
			if strings.HasPrefix(c.GetHeader("Accept-Language"), "zh") {
				v.Error = domain.Message(v.Error)
				switch input.Action {
				case "instance.records", "storage.pools", "storage.list", "nat.list", "web.list", "guest.failover.get", "task.get":
					v.Result = localizeHostResult(v.Result)
				}
			}
			hostReply(c, http.StatusOK, v, err)
		}
	})
	admin.POST("/managed-hosts/:host/tasks", func(c *gin.Context) {
		var input struct {
			Key       string             `json:"key"`
			Operation hostwire.Operation `json:"operation"`
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			if input.Operation.Action == "instance.create" || input.Operation.Action == "dvd" || input.Operation.Action == "disk.reinstall" {
				var params map[string]json.RawMessage
				if json.Unmarshal(input.Operation.Params, &params) == nil {
					var text string
					if raw := params["mediaId"]; len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
						value, parseErr := strconv.ParseInt(text, 10, 64)
						if parseErr != nil || value <= 0 || strconv.FormatInt(value, 10) != text {
							hostReply(c, 0, nil, hostcontrol.ErrInvalid)
							return
						}
						params["mediaId"] = json.RawMessage(text)
						input.Operation.Params, _ = json.Marshal(params)
					}
				}
			}
			v, err := hub.Submit(c.Request.Context(), id, getPrincipal(c).ID, input.Key, input.Operation)
			hostReply(c, http.StatusAccepted, v, err)
		}
	})
	admin.POST("/managed-hosts/:host/resource-ids", func(c *gin.Context) {
		var input struct {
			Count int `json:"count"`
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			ids, err := control.ResourceIDs(c.Request.Context(), id, input.Count)
			hostReply(c, http.StatusOK, ids, err)
		}
	})
	admin.GET("/managed-hosts/:host/tasks", func(c *gin.Context) {
		if id, ok := hostParam(c, "host"); ok {
			before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
			limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "50"))
			if err != nil || limitErr != nil || before < 0 || limit < 1 || limit > 100 {
				hostReply(c, 0, nil, hostcontrol.ErrInvalid)
				return
			}
			v, err := hub.Tasks(c.Request.Context(), id, before, limit)
			hostReply(c, http.StatusOK, v, err)
		}
	})
	admin.GET("/managed-hosts/:host/tasks/:task", func(c *gin.Context) {
		id, ok := hostParam(c, "host")
		if !ok {
			return
		}
		if task, ok := hostParam(c, "task"); ok {
			v, err := hub.Task(c.Request.Context(), id, task)
			hostReply(c, http.StatusOK, v, err)
		}
	})
}

func localizeHostResult(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`"error"`)) && !bytes.Contains(raw, []byte(`"lastError"`)) {
		return raw
	}
	var data any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&data) != nil {
		return raw
	}
	domain.LocalizeStatus(data)
	if encoded, err := json.Marshal(data); err == nil {
		return encoded
	}
	return raw
}

func hostParam(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		apiFailure(c, 400, "INVALID_FIELD", "路径参数 "+name+" 须为正整数。")
		return 0, false
	}
	return id, true
}

func readHostInput(c *gin.Context, dst any) bool {
	const limit = (64 << 10) + 4096
	v, err := io.ReadAll(io.LimitReader(c.Request.Body, limit+1))
	if err == nil && len(v) > limit {
		writeError(c, domain.ErrHostBodySize)
		return false
	}
	if err == nil {
		err = hostwire.Strict(v, dst)
	}
	if err != nil {
		if strings.HasPrefix(err.Error(), "json: unknown field") {
			apiFailure(c, 400, "INVALID_FIELD", "请求包含未定义的字段，请核对控制器接口参数。")
		} else {
			bindingFailure(c, dst, err)
		}
		return false
	}
	return true
}

func hostReply(c *gin.Context, status int, body any, err error) {
	c.Header("Cache-Control", "no-store")
	if err == nil {
		if status == http.StatusNoContent {
			c.Status(status)
		} else {
			switch v := body.(type) {
			case hostcontrol.Task:
				v.Error = domain.Message(v.Error)
				body = v
			case []hostcontrol.Task:
				for i := range v {
					v[i].Error = domain.Message(v[i].Error)
				}
			}
			c.JSON(status, body)
		}
		return
	}
	writeError(c, err)
}

func controllerPermission(path, method string) string {
	if path != "/managed-hosts" && !strings.HasPrefix(path, "/managed-hosts/") {
		return ""
	}
	if strings.HasPrefix(path, "/managed-hosts/pair") {
		return "nodes.write"
	}
	if method == http.MethodGet || strings.HasSuffix(path, "/sample") || strings.HasSuffix(path, "/query") {
		return "nodes.read"
	}
	return "nodes.write"
}

type hostSocket struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *hostSocket) Close() error { return s.conn.Close() }
func (s *hostSocket) Send(v hostwire.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	return s.conn.WriteJSON(v)
}
func (s *hostSocket) Receive(timeout time.Duration) (hostwire.Message, error) {
	var v hostwire.Message
	if err := s.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return v, err
	}
	kind, data, err := s.conn.ReadMessage()
	if err != nil {
		return v, err
	}
	if kind != websocket.TextMessage {
		return v, hostcontrol.ErrInvalid
	}
	err = hostwire.Strict(data, &v)
	return v, err
}
