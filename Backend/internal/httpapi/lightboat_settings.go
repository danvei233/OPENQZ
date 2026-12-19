package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"openqz/internal/lightboat"
)

func (s *Server) lightboatSettings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	user, err := s.service.Admin(ctx, getPrincipal(c).ID)
	if err != nil {
		writeError(c, err)
		return
	}
	if !user.Super {
		apiFailure(c, 403, "FORBIDDEN", "仅超级管理员可管理财务接口密钥")
		return
	}
	svc := s.config.Lightboat
	if svc == nil {
		apiFailure(c, 503, "BILLING_UNAVAILABLE", "财务接口未初始化，请检查主控只读模式和启动日志中的轻舟编号校验结果")
		return
	}
	if c.Request.Method == http.MethodPut {
		var input struct {
			Enabled *bool  `json:"enabled"`
			Key     string `json:"key"`
		}
		if c.ShouldBindJSON(&input) != nil || input.Enabled == nil || (!*input.Enabled && input.Key != "") {
			apiFailure(c, 400, "INVALID_SETTINGS", "请指定是否启用对接，停用时请勿传入密钥")
			return
		}
		if *input.Enabled && !lightboat.ValidKey(input.Key) {
			apiFailure(c, 400, "INVALID_API_KEY", "API Key 至少 24 字节，不能包含换行或首尾空格")
			return
		}
		if err := svc.SetKey(ctx, input.Key); err != nil {
			writeError(c, err)
			return
		}
		c.JSON(200, lightboat.KeyStatus{Enabled: *input.Enabled, Source: "panel"})
		return
	}
	status, err := svc.KeyStatus(ctx, s.config.LightboatKey)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(200, status)
}
