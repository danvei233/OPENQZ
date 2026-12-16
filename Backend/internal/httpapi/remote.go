package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
	"openqz/internal/master"
)

type remoteGrant struct {
	target            master.RemoteTarget
	id, kind, session string
	until             time.Time
	reverse           chan *websocket.Conn
}
type remoteStore struct {
	mu      sync.Mutex
	entries map[string]remoteGrant
}

func (s *remoteStore) put(key string, g remoteGrant, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]remoteGrant)
	}
	now := time.Now()
	for k, v := range s.entries {
		if !now.Before(v.until) {
			delete(s.entries, k)
		}
	}
	if len(s.entries) >= 1024 {
		return false
	}
	g.until = now.Add(ttl)
	s.entries[key] = g
	return true
}
func (s *remoteStore) take(key string) (remoteGrant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.entries[key]
	delete(s.entries, key)
	return g, ok && time.Now().Before(g.until)
}
func remoteBearer(c *gin.Context) string {
	return strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "))
}
func (s *Server) launchRemote(c *gin.Context) {
	if s.config.HostHub == nil {
		apiFailure(c, 503, "REMOTE_DISABLED", "远程连接服务未启用")
		return
	}
	id, kind := c.Param("id"), c.Param("kind")
	t, err := s.service.RemoteTarget(c.Request.Context(), getPrincipal(c), id, kind)
	if err != nil {
		writeError(c, err)
		return
	}
	s.issueRemote(c, t, id, kind)
}

func (s *Server) issueRemote(c *gin.Context, t master.RemoteTarget, id, kind string) {
	token, err := hostwire.Random()
	if err != nil || !s.remote.put("launch:"+token, remoteGrant{target: t, id: id, kind: kind, session: remoteBearer(c)}, time.Minute) {
		apiFailure(c, 503, "REMOTE_TICKET_UNAVAILABLE", "远程连接凭证创建失败，请稍后重新打开远程连接。")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(201, gin.H{"ticket": token, "protocol": t.Protocol})
}

// A controller can also have machines without a billing record. Only full
// administrators with both permissions may request a node inventory session.
func (s *Server) nodeRemoteTarget(ctx context.Context, p master.Principal, h, i int64, kind string) (master.RemoteTarget, error) {
	var t master.RemoteTarget
	if p.Kind != "admin" {
		return t, master.ErrForbidden
	}
	permissions, e := s.service.EffectivePermissions(ctx, p.ID)
	if e != nil || !permissions["nodes.write"] || !permissions["instances.write"] {
		return t, master.ErrForbidden
	}
	hosts, e := s.config.HostControl.Hosts(ctx)
	if e != nil {
		return t, e
	}
	for _, node := range hosts {
		if node.ID != h || node.RevokedAt != nil {
			continue
		}
		switch node.Platform {
		case "hyperv":
			t.Protocol = "vmconnect"
		case "kvm", "pve":
			t.Protocol = "vnc"
		}
	}
	if t.Protocol == "" {
		return t, master.ErrNotFound
	}
	query := func(action string, v any) error {
		r, e := s.config.HostHub.Query(ctx, h, hostwire.Operation{Action: action, InstanceID: i})
		if e != nil {
			return e
		}
		if r.State != "succeeded" || json.Unmarshal(r.Result, v) != nil {
			if action == "guest.status" {
				return fmt.Errorf("%w: 读取来宾服务状态失败，请检查来宾代理及宿主机连接", master.ErrConflict)
			}
			return fmt.Errorf("%w: 读取虚拟机信息失败，请刷新宿主机实例列表", master.ErrConflict)
		}
		return nil
	}
	var machine struct {
		ID                int64
		Name, GUID, State string
	}
	if err := query("get", &machine); err != nil {
		return t, err
	}
	if machine.ID != i || machine.Name == "" || machine.GUID == "" {
		return t, fmt.Errorf("%w: 虚拟机身份校验失败，请刷新宿主机实例列表并核对绑定", master.ErrConflict)
	}
	if machine.State != "Running" {
		return t, fmt.Errorf("%w: 虚拟机尚未运行，请先确认开机状态", master.ErrConflict)
	}
	t.Host, t.Instance, t.VM, t.Name = h, i, machine.GUID, machine.Name
	switch kind {
	case "console":
	case "desktop":
		var guest struct {
			State       string
			Environment struct{ OS string }
		}
		if err := query("guest.status", &guest); err != nil {
			return t, err
		}
		if guest.State != "online" {
			return t, fmt.Errorf("%w: 来宾服务尚未上线，请检查来宾代理是否启动", master.ErrConflict)
		}
		switch guest.Environment.OS {
		case "linux":
			t.Protocol = "ssh"
		case "windows":
			t.Protocol = "rdp"
		default:
			return t, fmt.Errorf("%w: 暂未识别到 Windows 或 Linux 系统，请检查来宾代理上报的系统类型", master.ErrConflict)
		}
	default:
		return t, master.ErrInvalid
	}
	return t, nil
}
func (s *Server) launchNodeRemote(c *gin.Context) {
	h, ok := hostParam(c, "host")
	if !ok {
		return
	}
	i, ok := hostParam(c, "machine")
	if !ok {
		return
	}
	t, e := s.nodeRemoteTarget(c.Request.Context(), getPrincipal(c), h, i, c.Param("kind"))
	if e != nil {
		writeError(c, e)
		return
	}
	s.issueRemote(c, t, "", c.Param("kind"))
}
func (s *Server) authorizedRemote(ctx context.Context, g remoteGrant) bool {
	p, e := s.service.Session(ctx, g.session)
	if e != nil {
		return false
	}
	if g.id == "" {
		t, e := s.nodeRemoteTarget(ctx, p, g.target.Host, g.target.Instance, g.kind)
		return e == nil && t == g.target
	}
	t, e := s.service.RemoteTarget(ctx, p, g.id, g.kind)
	return e == nil && t == g.target
}
func (s *Server) remoteCall(ctx context.Context, id int64, req hostwire.RemoteRequest) (hostwire.RemoteReply, error) {
	var reply hostwire.RemoteReply
	b, err := json.Marshal(req)
	if err != nil {
		return reply, err
	}
	r, err := s.config.HostHub.ConsoleRequest(ctx, id, b)
	if err != nil {
		return reply, err
	}
	if r.State != "succeeded" {
		return reply, errors.New(r.Error)
	}
	err = json.Unmarshal(r.Result, &reply)
	return reply, err
}
func (s *Server) prepareRemote(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	prefix := "launch:"
	if c.GetHeader("X-Remote-Resume") == "1" {
		prefix = "resume:"
	}
	g, ok := s.remote.take(prefix + remoteBearer(c))
	ctx := c.Request.Context()
	if !ok || !s.authorizedRemote(ctx, g) {
		apiFailure(c, 403, "REMOTE_GRANT_EXPIRED", "连接授权已失效，请从原实例重新打开")
		return
	}
	key, err := hostwire.Random()
	if err != nil {
		apiFailure(c, 503, "REMOTE_TICKET_UNAVAILABLE", "远程连接凭证创建失败，请稍后重新打开远程连接。")
		return
	}
	t := g.target
	reply, err := s.remoteCall(ctx, t.Host, hostwire.RemoteRequest{Operation: "remote", Ticket: key, Instance: t.Instance, Name: t.Name, VM: t.VM, Protocol: t.Protocol})
	resume, randomErr := hostwire.Random()
	if err != nil || randomErr != nil || !s.remote.put("relay:"+key, g, 3*time.Minute) {
		// A transient node outage must not strand a reconnecting tab.
		if prefix == "resume:" && err != nil {
			if left := time.Until(g.until); left > 0 {
				s.remote.put(prefix+remoteBearer(c), g, left)
			}
		}
		apiFailure(c, 503, "CONTROLLER_UNAVAILABLE", "控制器暂未就绪，请检查节点版本和连接状态")
		return
	}
	if !s.config.Certificates.Allows(t.Host, reply.Direct) {
		reply.Direct = ""
	}
	info := gin.H{"name": t.Name, "protocol": t.Protocol, "ticket": key, "direct": reply.Direct}
	// A single-use continuation is scoped to the original login and exact
	// controller/instance/owner tuple. It is never a valid socket ticket.
	if s.remote.put("resume:"+resume, g, 3*time.Hour) {
		info["resume"] = resume
	}
	if t.Protocol == "rdp" && g.id != "" && g.kind == "desktop" {
		if p, e := s.service.Session(ctx, g.session); e == nil {
			if creds, e := s.service.InstanceCredentials(ctx, p, g.id); e == nil && creds.SystemPassword != "" && creds.SystemPassword != "-" {
				info["login"] = gin.H{"username": "Administrator", "password": creds.SystemPassword}
			}
		}
	}
	c.JSON(200, info)
}

// Only a node receiving the reverse secret over the enrolled channel can
// join the browser socket. The node consumes the same grant for either path.
func (s *Server) reverseRemote(c *gin.Context) {
	g, ok := s.remote.take("reverse:" + remoteBearer(c))
	if !ok {
		c.Status(403)
		return
	}
	up := websocket.Upgrader{}
	conn, e := up.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	select {
	case g.reverse <- conn:
	case <-time.After(5 * time.Second):
		conn.Close()
	}
}
func (s *Server) relayRemote(c *gin.Context) {
	protocols := websocket.Subprotocols(c.Request)
	if len(protocols) != 2 || protocols[0] != "binary" || !strings.HasPrefix(protocols[1], "oqz.") {
		c.Status(403)
		return
	}
	key := strings.TrimPrefix(protocols[1], "oqz.")
	g, ok := s.remote.take("relay:" + key)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	if !ok || !s.authorizedRemote(ctx, g) {
		c.Status(403)
		return
	}
	reverse, e := hostwire.Random()
	g.reverse = make(chan *websocket.Conn)
	if e != nil || !s.remote.put("reverse:"+reverse, g, 45*time.Second) {
		c.Status(503)
		return
	}
	defer s.remote.take("reverse:" + reverse)
	up := websocket.Upgrader{Subprotocols: []string{"binary"}, CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == "https://"+r.Host
	}}
	client, e := up.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	defer client.Close()
	if _, e = s.remoteCall(ctx, g.target.Host, hostwire.RemoteRequest{Operation: "relay", Ticket: key, Reverse: reverse}); e != nil {
		client.WriteJSON(gin.H{"error": "连接已过期或已被使用，请从原实例重新进入"})
		return
	}
	select {
	case node := <-g.reverse:
		cancel()
		defer node.Close()
		bridgeRemote(client, node)
	case <-ctx.Done():
		client.WriteJSON(gin.H{"error": "等待控制器接入超时"})
	}
}

func bridgeRemote(a, b *websocket.Conn) {
	done := make(chan struct{}, 2)
	copySocket := func(dst, src *websocket.Conn) {
		defer func() { done <- struct{}{} }()
		src.SetReadLimit(4 << 20)
		src.SetPongHandler(func(string) error { return src.SetReadDeadline(time.Now().Add(75 * time.Second)) })
		src.SetReadDeadline(time.Now().Add(75 * time.Second))
		for {
			kind, data, err := src.ReadMessage()
			if err != nil || (kind != websocket.BinaryMessage && src == a) {
				return
			}
			dst.SetWriteDeadline(time.Now().Add(20 * time.Second))
			if dst.WriteMessage(kind, data) != nil {
				return
			}
		}
	}
	go copySocket(a, b)
	go copySocket(b, a)
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			for _, c := range []*websocket.Conn{a, b} {
				if c.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
					return
				}
			}
		}
	}
}
