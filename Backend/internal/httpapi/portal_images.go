package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) portalImages(c *gin.Context) {
	images, err := s.service.PortalImages(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, images)
}
