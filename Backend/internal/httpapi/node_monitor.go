package httpapi

import (
	"github.com/gin-gonic/gin"
	"net/http"
)

func (s *Server) nodeMonitor(c *gin.Context) {
	result, err := s.service.MonitorNode(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
func (s *Server) nodeNetworkMonitor(c *gin.Context) {
	result, err := s.service.MonitorNodeNetwork(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
