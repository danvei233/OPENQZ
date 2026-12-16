package httpapi

import (
	"github.com/gin-gonic/gin"
	"net/http"
)

func (s *Server) migrateInstance(c *gin.Context) {
	var input struct {
		TargetNodeID string `json:"targetNodeId" binding:"required,max=32"`
		OSPassword   string `json:"osPassword" binding:"max=128"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	task, err := s.service.Migrate(c.Request.Context(), getPrincipal(c), c.Param("id"), input.TargetNodeID, input.OSPassword)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) cancelMigration(c *gin.Context) {
	task, err := s.service.CancelMigration(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}
