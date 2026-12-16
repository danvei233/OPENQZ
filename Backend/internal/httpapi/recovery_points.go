package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) recoveryPoints(c *gin.Context) {
	rows, err := s.service.RecoveryPoints(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Param("kind"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) recoveryPointAction(c *gin.Context, action string) {
	task, err := s.service.ManageRecoveryPoint(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Param("kind"), action, c.Param("pointId"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) createRecoveryPoint(c *gin.Context)  { s.recoveryPointAction(c, "create") }
func (s *Server) restoreRecoveryPoint(c *gin.Context) { s.recoveryPointAction(c, "restore") }
func (s *Server) removeRecoveryPoint(c *gin.Context)  { s.recoveryPointAction(c, "remove") }

func (s *Server) setRecoveryPointLimits(c *gin.Context) {
	var input struct {
		SnapshotLimit  *int `json:"snapshotLimit" binding:"required,min=0,max=1000"`
		BackupLimit    *int `json:"backupLimit" binding:"required,min=0,max=1000"`
		ReinstallLimit *int `json:"reinstallLimit" binding:"omitempty,min=0,max=1000"`
	}
	if !bindJSON(c, &input) {
		return
	}
	if err := s.service.SetRecoveryPointLimits(c.Request.Context(), c.Param("id"), *input.SnapshotLimit, *input.BackupLimit, input.ReinstallLimit); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) labelRecoveryPoint(c *gin.Context) {
	var in struct {
		Label string `json:"label" binding:"required,max=80"`
	}
	if !bindJSON(c, &in) {
		return
	}
	if err := s.service.LabelRecoveryPoint(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Param("kind"), c.Param("pointId"), in.Label); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
