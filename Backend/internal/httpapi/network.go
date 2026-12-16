package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) instanceNetwork(c *gin.Context) {
	network, err := s.service.InstanceNetwork(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, network)
}

func (s *Server) resetInstanceNetwork(c *gin.Context) {
	task, err := s.service.ResetInstanceNetwork(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) changeInstanceIP(c *gin.Context) {
	var input struct {
		Action     string `json:"action" binding:"required,oneof=add remove primary"`
		ResourceID string `json:"resourceId" binding:"required,max=32"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	task, err := s.service.ChangeInstanceIP(c.Request.Context(), c.Param("id"), input.Action, input.ResourceID)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

