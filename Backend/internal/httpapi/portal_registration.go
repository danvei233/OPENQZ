package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

func (s *Server) registerCustomer(c *gin.Context) {
	var input struct {
		Username             string `json:"username" binding:"required,max=160"`
		DisplayName          string `json:"displayName" binding:"required,max=160"`
		Password             string `json:"password" binding:"required,max=128"`
		PasswordConfirmation string `json:"passwordConfirmation" binding:"required,max=128"`
	}
	if !bindJSON(c, &input) {
		return
	}
	if input.Password != input.PasswordConfirmation {
		apiFailure(c, http.StatusBadRequest, "PASSWORD_MISMATCH", "两次输入的密码不同，请重新确认。")
		return
	}
	customer, err := s.service.AddCustomer(c.Request.Context(), input.Username, input.DisplayName, input.Password)
	if errors.Is(err, master.ErrConflict) {
		apiFailure(c, http.StatusConflict, "ACCOUNT_EXISTS", "该账号已存在，请更换账号。")
		return
	}
	if errors.Is(err, master.ErrInvalid) {
		apiFailure(c, http.StatusBadRequest, "INVALID_REGISTRATION", "请检查账号、显示名和密码格式，密码须为 8–72 字节。")
		return
	}
	if err != nil {
		writeError(c, err)
		return
	}
	token, err := s.service.LoginPortal(c.Request.Context(), "customer", customer.Username, input.Password)
	if err != nil {
		apiFailure(c, http.StatusInternalServerError, "ACCOUNT_CREATED_LOGIN_FAILED", "账号已创建，请使用客户账号登录。")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"token": token})
}
