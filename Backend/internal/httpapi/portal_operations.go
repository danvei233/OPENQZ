package httpapi

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"openqz/domain"
	"openqz/internal/master"
)

func (s *Server) portalGuestStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	result, err := s.service.GuestStatus(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalGuestGrowRoot(c *gin.Context) {
	var input struct {
		Confirm bool `json:"confirm" binding:"required"`
	}
	if !bindJSON(c, &input) {
		return
	}
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "guest-grow-root", nil)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"beforeBytes": result["beforeBytes"], "afterBytes": result["afterBytes"]})
}

func (s *Server) portalGuestFailover(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "guest-failover-get", nil)
	if err != nil {
		writeError(c, err)
		return
	}
	if policy, ok := result["policy"].(map[string]any); ok {
		if msg, ok := policy["lastError"].(string); ok {
			policy["lastError"] = domain.Message(msg)
		}
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalSetGuestFailover(c *gin.Context) {
	var input struct {
		Mode        string `json:"mode" binding:"required,oneof=auto manual disabled"`
		Ports       string `json:"ports" binding:"required,oneof=all remote"`
		ProbeTarget string `json:"probeTarget" binding:"max=253"`
		Active      *bool  `json:"active"`
	}
	if !bindJSON(c, &input) {
		return
	}
	values := map[string]any{"mode": input.Mode, "ports": input.Ports, "probeTarget": input.ProbeTarget}
	if input.Active != nil {
		values["active"] = *input.Active
	}
	s.instanceOperationMutation(c, "guest-failover-set", values)
}

func (s *Server) portalMonitor(c *gin.Context) {
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "monitor", nil)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalThumbnail(c *gin.Context) {
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "thumbnail", nil)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalMonitorHistory(c *gin.Context) {
	metric := c.Param("metric")
	if metric != "cpu" && metric != "memory" && metric != "network" {
		apiFailure(c, 400, "INVALID_FIELD", "监控指标 metric 可选值为 cpu、memory、network。")
		return
	}
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "history-"+metric, nil)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalVNC(c *gin.Context) {
	secure := c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https"
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "vnc", map[string]any{"secure": secure})
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalISOList(c *gin.Context) {
	refresh := c.Query("refresh") == "1" || strings.EqualFold(c.Query("refresh"), "true")
	result, err := s.service.PortalOperation(c.Request.Context(), getPrincipal(c), c.Param("id"), "iso-list", map[string]any{"refresh": refresh})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalISOMount(c *gin.Context) {
	var input struct {
		ISO *string `json:"iso" binding:"required,max=255"`
	}
	if !bindJSON(c, &input) {
		return
	}
	s.instanceOperationMutation(c, "iso-mount", map[string]any{"iso": *input.ISO})
}

func (s *Server) portalBootOrder(c *gin.Context) {
	var input struct {
		Boot string `json:"boot" binding:"required,oneof=IDE CD"`
	}
	if !bindJSON(c, &input) {
		return
	}
	s.instanceOperationMutation(c, "boot-order", map[string]any{"boot": input.Boot})
}

func (s *Server) portalSystemPassword(c *gin.Context) {
	var input struct {
		Password string `json:"password" binding:"required,min=8,max=128"`
	}
	if !bindJSON(c, &input) {
		return
	}
	s.instanceOperationMutation(c, "password", map[string]any{"password": input.Password})
}

func (s *Server) portalSyncTime(c *gin.Context) {
	var input struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if !bindJSON(c, &input) {
		return
	}
	s.instanceOperationMutation(c, "sync-time", map[string]any{"enabled": *input.Enabled})
}

func (s *Server) instanceOperationMutation(c *gin.Context, action string, input map[string]any) {
	principal := getPrincipal(c)
	result, err := s.service.PortalOperation(c.Request.Context(), principal, c.Param("id"), action, input)
	if err != nil {
		writeError(c, err)
		return
	}
	if principal.Kind == "admin" || principal.Kind == master.AdminEmbedPrincipal {
		// Admin callers only need acknowledgement; keep node response data private.
		result = gin.H{"ok": true}
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalPanelPassword(c *gin.Context) {
	var input struct {
		Password string `json:"password" binding:"required,min=6,max=72"`
	}
	if !bindJSON(c, &input) {
		return
	}
	if err := s.service.SetPanelPassword(c.Request.Context(), getPrincipal(c), c.Param("id"), input.Password); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) instanceCredentials(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	result, err := s.service.InstanceCredentials(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) portalGuestTerminal(c *gin.Context) {
	var in struct {
		Op     string `json:"op" binding:"required,oneof=open read write resize close"`
		Handle string `json:"handle" binding:"max=64"`
		Data   string `json:"data" binding:"max=22000"`
		Rows   uint16 `json:"rows"`
		Cols   uint16 `json:"cols"`
	}
	if !bindJSON(c, &in) {
		return
	}
	pr := getPrincipal(c)
	v, e := s.service.PortalOperation(c.Request.Context(), pr, c.Param("id"), "guest-terminal", map[string]any{"op": in.Op, "handle": in.Handle, "data": in.Data, "rows": in.Rows, "cols": in.Cols})
	if e != nil {
		writeError(c, e)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, v)
}
