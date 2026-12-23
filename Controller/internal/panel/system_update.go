package panel

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"openqz/update/updater"
)

func (s *Server) systemUpdate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	m := s.Updater
	if m == nil {
		problem(c, http.StatusServiceUnavailable, "控制器更新服务未启用")
		return
	}
	// The admin-only service pipe and authenticated master bridge supply
	// these prefixes. Never grant access to a plugin or integration asset key.
	host := strconv.FormatInt(s.HostID, 10)
	prefix := c.GetHeader("X-OpenQZ-Panel-Prefix")
	if s.HostID <= 0 || (prefix != "/panel" && prefix != "/host-console/"+host) {
		problem(c, http.StatusForbidden, "仅限控制器管理面板操作")
		return
	}
	actor := "controller-" + host
	action := strings.TrimPrefix(c.FullPath(), "/api/v1/system-update")
	var err error
	var audit string
	switch action {
	case "/check":
		err = m.Check(c.Request.Context())
	case "/enroll":
		if e := m.AllowPasswordAttempt(actor); e != nil {
			problem(c, http.StatusTooManyRequests, e)
			return
		}
		key, e := m.Enroll(actor)
		if e != nil {
			err = e
			break
		}
		c.JSON(http.StatusOK, gin.H{"secret": key.Secret(), "uri": key.URL()})
		return
	case "/settings":
		var in struct {
			updater.Settings
			Code string `json:"code" binding:"required,len=6,numeric"`
		}
		if c.ShouldBindJSON(&in) != nil {
			problem(c, http.StatusBadRequest, "请填写更新设置和六位动态验证码")
			return
		}
		err = m.Configure(actor, in.Code, in.Settings)
		audit = fmt.Sprintf("settings source=%s channel=%s auto_check=%t", in.Source, in.Channel, in.AutoCheck)
	case "/install", "/rollback":
		var in struct {
			Version string `json:"version" binding:"required,max=128"`
			Code    string `json:"code" binding:"required,len=6,numeric"`
		}
		if c.ShouldBindJSON(&in) != nil {
			problem(c, http.StatusBadRequest, "请填写目标版本和六位动态验证码")
			return
		}
		err = m.Execute(actor, in.Code, action[1:], in.Version)
		audit = fmt.Sprintf("%s version=%s", action[1:], in.Version)
	}
	if err != nil {
		problem(c, http.StatusBadRequest, err)
		return
	}
	if audit != "" && s.Manager != nil && s.Manager.Log != nil {
		s.Manager.Log.Write("core", "info", fmt.Sprintf("controller update %s via %s: %s", actor, prefix, audit))
	}
	c.JSON(http.StatusOK, m.Status(actor))
}
