package httpapi

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"openqz/internal/updater"
)

// Routes inherit admin authentication, RBAC and mutation auditing. The latter
// logs only the route, operator and status, never credentials or TOTP seeds.
func (s *Server) systemUpdate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	m := s.config.Updater
	if m == nil {
		apiFailure(c, 503, "UPDATE_DISABLED", "主控更新服务未启用")
		return
	}
	actor := getPrincipal(c).ID
	action := strings.TrimPrefix(c.FullPath(), "/api/v1/admin/system-update")
	var err error
	switch action {
	case "/check":
		err = m.Check(c.Request.Context())
	case "/enroll":
		var in struct {
			Password string `json:"password" binding:"required,max=256"`
		}
		if !bindJSON(c, &in) {
			return
		}
		if err = m.AllowPasswordAttempt(actor); err != nil {
			apiFailure(c, 429, "UPDATE_RATE_LIMIT", err.Error())
			return
		}
		if !s.service.ConfirmAdminPassword(c.Request.Context(), actor, in.Password) {
			apiFailure(c, 403, "PASSWORD_MISMATCH", "管理员密码错误")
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
		if !bindJSON(c, &in) {
			return
		}
		err = m.Configure(actor, in.Code, in.Settings)
	case "/install", "/rollback":
		var in struct {
			Version string `json:"version" binding:"required,max=128"`
			Code    string `json:"code" binding:"required,len=6,numeric"`
		}
		if !bindJSON(c, &in) {
			return
		}
		err = m.Execute(actor, in.Code, action[1:], in.Version)
	}
	if err != nil {
		apiFailure(c, http.StatusBadRequest, "UPDATE_REJECTED", err.Error())
		return
	}
	c.JSON(http.StatusOK, m.Status(actor))
}
