package httpapi

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const adminEmbedPermission = "instances.read"

type workspaceRoute struct {
	method, path, permission string
	handler                  gin.HandlerFunc
}

// This list is both the workspace route registration and the delegation allowlist.
// In particular, VNC permits control of the guest despite using a GET request.
func (s *Server) instanceWorkspaceRoutes() []workspaceRoute {
	const read, write = "instances.read", "instances.write"
	return []workspaceRoute{
		{http.MethodGet, "/instances/:id", read, s.instance},
		{http.MethodGet, "/instances/:id/images", read, s.portalImages},
		{http.MethodGet, "/instances/:id/monitor", read, s.portalMonitor},
		{http.MethodPost, "/instances/:id/guest/terminal", write, s.portalGuestTerminal},
		{http.MethodPost, "/instances/:id/guest/grow-root", write, s.portalGuestGrowRoot},
		{http.MethodGet, "/instances/:id/guest", read, s.portalGuestStatus},
		{http.MethodGet, "/instances/:id/guest/failover", read, s.portalGuestFailover},
		{http.MethodPut, "/instances/:id/guest/failover", write, s.portalSetGuestFailover},
		{http.MethodGet, "/instances/:id/thumbnail", read, s.portalThumbnail},
		{http.MethodGet, "/instances/:id/history/:metric", read, s.portalMonitorHistory},
		{http.MethodGet, "/instances/:id/vnc", write, s.portalVNC},
		{http.MethodPost, "/instances/:id/remote/:kind", write, s.launchRemote},
		{http.MethodGet, "/instances/:id/vnc/session", write, s.issueConsoleSession},
		{http.MethodGet, "/instances/:id/isos", read, s.portalISOList},
		{http.MethodPost, "/instances/:id/iso", write, s.portalISOMount},
		{http.MethodPost, "/instances/:id/boot-order", write, s.portalBootOrder},
		{http.MethodPost, "/instances/:id/system-password", write, s.portalSystemPassword},
		{http.MethodGet, "/instances/:id/credentials", write, s.instanceCredentials},
		{http.MethodPost, "/instances/:id/panel-password", write, s.portalPanelPassword},
		{http.MethodPost, "/instances/:id/sync-time", write, s.portalSyncTime},
		{http.MethodGet, "/instances/:id/recovery-points/:kind", read, s.recoveryPoints},
		{http.MethodPost, "/instances/:id/recovery-points/:kind", write, s.createRecoveryPoint},
		{http.MethodPost, "/instances/:id/recovery-points/:kind/:pointId/restore", write, s.restoreRecoveryPoint},
		{http.MethodDelete, "/instances/:id/recovery-points/:kind/:pointId", write, s.removeRecoveryPoint},
		{http.MethodGet, "/instances/:id/network/rules", read, s.instanceNetworkRules},
		{http.MethodGet, "/instances/:id/network/ports/available", read, s.availableInstancePorts},
		{http.MethodPost, "/instances/:id/network/rules", write, s.addInstanceNetworkRule},
		{http.MethodDelete, "/instances/:id/network/rules/:ruleId", write, s.removeInstanceNetworkRule},
		{http.MethodGet, "/instances/:id/tasks", read, s.instanceTasks},
		{http.MethodPost, "/instances/:id/actions", write, s.adminAction},
	}
}

func (s *Server) issueAdminEmbedSession(c *gin.Context) {
	token := strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "))
	session, err := s.service.IssueAdminEmbedSession(c.Request.Context(), token, c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, session)
}
