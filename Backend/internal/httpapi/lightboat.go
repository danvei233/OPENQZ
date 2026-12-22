package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	hostwire "openqz/host-protocol"
	"openqz/internal/lightboat"
	"openqz/internal/master"
)

func (s *Server) lightboatRoutes(r *gin.Engine) {
	if s.config.Lightboat == nil {
		return
	}
	for _, base := range []string{"/index.php/api/cloud/", "/api/cloud/"} {
		for _, a := range strings.Fields("task_info area line product mirror_image hostlist security_acl_list nat_acl_list findport") {
			r.GET(base+a, s.lightboatAction(a))
		}
		for _, a := range strings.Fields("task_info create_host hostinfo start shutdown reboot reset_os reset_password elastic_update lock unlock renew delete panel vnc_view monitor add_port_host remove_port_host backups_list backups_add backups_del backups_restore snapshot_list snapshot_add snapshot_del snapshot_restore security_acl_add security_acl_del") {
			r.POST(base+a, s.lightboatAction(a))
		}
	}
	r.POST("/api/v1/portal/lightboat", s.redeemLightboat)
}
func (s *Server) lightboatAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		success := 1
		if action == "findport" {
			success = 0
		}
		key, ok := s.activeLightboatKey(c)
		if !ok {
			return
		}
		if len(c.Request.Header.Values("apikey")) != 1 || !key.Accepts(c.GetHeader("apikey")) {
			c.JSON(401, gin.H{"code": 1 - success, "msg": "请核对当前主控的轻舟接口密钥"})
			return
		}
		ctx := c.Request.Context()
		status := 200
		if c.Request.Method == http.MethodPost && action != "task_info" && action != "hostinfo" && action != "monitor" && !strings.HasSuffix(action, "_list") {
			defer func() {
				_ = s.service.RecordAuditLog(ctx, master.AuditLog{Actor: "lightboat", Method: c.Request.Method, Path: c.Request.URL.Path, IP: c.ClientIP(), Status: status})
			}()
		}
		if c.Request.ParseForm() != nil {
			status = 400
			c.JSON(400, gin.H{"code": 1 - success, "msg": "请求参数格式错误"})
			return
		}
		form := c.Request.Form
		for _, values := range form {
			if len(values) != 1 {
				status = 400
				c.JSON(400, gin.H{"code": 1 - success, "msg": "请勿重复提交同一字段"})
				return
			}
		}
		var data any
		var err error
		if action == "panel" || action == "vnc_view" {
			var target string
			target, err = s.lightboatLaunch(c, action, form)
			if err == nil {
				status = 302
				c.Redirect(302, target)
				return
			}
		} else {
			data, err = s.config.Lightboat.Execute(ctx, action, form)
		}
		if err != nil {
			var msg string
			status, _, msg = classifyError(err)
			response := gin.H{"code": 1 - success, "msg": msg}
			if fields, ok := data.(map[string]any); ok && fields["task_id"] != nil {
				response["data"] = fields
			}
			c.JSON(200, response)
			return
		}
		if action == "findport" {
			c.JSON(200, gin.H{"code": 0, "content": data, "msg": "成功"})
			return
		}
		c.JSON(200, gin.H{"code": 1, "data": data, "msg": "成功"})
	}
}
func (s *Server) lightboatLaunch(c *gin.Context, action string, form url.Values) (string, error) {
	ctx := c.Request.Context()
	name, pwd := form.Get("host_name"), form.Get("panel_password")
	var i master.Instance
	var err error
	if action == "vnc_view" {
		i, err = s.config.Lightboat.Instance(ctx, form)
		if err != nil {
			return "", err
		}
		creds, e := s.service.InstanceCredentials(ctx, master.Principal{Kind: "instance", ID: i.ID}, i.ID)
		if e != nil {
			return "", e
		}
		name, pwd = i.Name, creds.PanelPassword
	}
	token, err := s.service.LoginPortal(ctx, "instance", name, pwd)
	if err != nil {
		return "", err
	}
	kept := false
	defer func() {
		if !kept {
			_ = s.service.Logout(ctx, token)
		}
	}()
	p, err := s.service.Session(ctx, token)
	if err != nil {
		return "", err
	}
	ticket, err := hostwire.Random()
	if err != nil {
		return "", err
	}
	grant := remoteGrant{id: p.ID, kind: action, session: token}
	prefix, location := "billing:", "/#lightboat="
	if action == "vnc_view" {
		if p.ID != i.ID {
			return "", master.ErrForbidden
		}
		d, e := s.service.PortalConsole(ctx, i)
		if e != nil {
			return "", e
		}
		if d.WebRemote {
			if s.config.HostHub == nil {
				return "", master.ErrConflict
			}
			grant.kind = "console"
			grant.target, e = s.service.RemoteTarget(ctx, p, i.ID, grant.kind)
			if e != nil {
				return "", e
			}
			prefix, location = "launch:", "/remote/vnc/index.html#"
			if grant.target.Protocol == "vmconnect" {
				location = "/remote/rdp/index.html#"
			}
		} else if d.VirtualType != "kvm" {
			v, e := s.service.PortalOperation(ctx, p, i.ID, "vnc", map[string]any{"secure": c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https"})
			if e != nil {
				return "", e
			}
			raw, _ := v["url"].(string)
			u, e := url.Parse(raw)
			if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				return "", master.ErrConflict
			}
			return raw, nil
		}
	}
	if !s.remote.put(prefix+ticket, grant, time.Minute) {
		return "", master.ErrConflict
	}
	kept = true
	return location + ticket, nil
}
func (s *Server) redeemLightboat(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := s.activeLightboatKey(c); !ok {
		return
	}
	var in struct {
		Ticket string `json:"ticket"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.Ticket) != 43 {
		writeError(c, master.ErrInvalid)
		return
	}
	g, ok := s.remote.take("billing:" + in.Ticket)
	if !ok {
		writeError(c, master.ErrUnauthorized)
		return
	}
	ctx := c.Request.Context()
	p, e := s.service.Session(ctx, g.session)
	if e != nil || p.Kind != "instance" || p.ID != g.id {
		writeError(c, master.ErrUnauthorized)
		return
	}
	i, e := s.service.InstanceSnapshot(ctx, p, p.ID)
	if e != nil {
		writeError(c, e)
		return
	}
	c.JSON(200, gin.H{"token": g.session, "id": i.ID, "name": i.Name, "vnc": g.kind == "vnc_view"})
}

func (s *Server) activeLightboatKey(c *gin.Context) (lightboat.KeyStatus, bool) {
	key, err := s.config.Lightboat.KeyStatus(c.Request.Context(), s.config.LightboatKey)
	if err != nil {
		apiFailure(c, 503, "BILLING_UNAVAILABLE", "财务接口配置读取失败，请稍后重试")
		return lightboat.KeyStatus{}, false
	}
	if !key.Enabled {
		c.Status(404)
	}
	return key, key.Enabled
}
