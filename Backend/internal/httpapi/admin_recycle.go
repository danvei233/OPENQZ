package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) archivedAdmins(c *gin.Context) {
	rows, err := s.service.ArchivedAdmins(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) archivedRoles(c *gin.Context) {
	rows, err := s.service.ArchivedRoles(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) restoreAdmin(c *gin.Context) {
	adminRecycleResult(c, s.service.RestoreAdmin(c.Request.Context(), getPrincipal(c).ID, c.Param("username")))
}

func (s *Server) purgeAdmin(c *gin.Context) {
	adminRecycleResult(c, s.service.PurgeAdmin(c.Request.Context(), getPrincipal(c).ID, c.Param("username")))
}

func (s *Server) restoreRole(c *gin.Context) {
	adminRecycleResult(c, s.service.RestoreRole(c.Request.Context(), getPrincipal(c).ID, c.Param("id")))
}

func (s *Server) purgeRole(c *gin.Context) {
	adminRecycleResult(c, s.service.PurgeRole(c.Request.Context(), getPrincipal(c).ID, c.Param("id")))
}

func adminRecycleResult(c *gin.Context, err error) {
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
