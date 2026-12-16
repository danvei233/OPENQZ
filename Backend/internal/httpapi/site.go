package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

func (s *Server) siteSettings(c *gin.Context) {
	settings, err := s.service.SiteSettings(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (s *Server) saveSiteSettings(c *gin.Context) {
	var settings master.SiteSettings
	if !bindJSON(c, &settings) {
		return
	}
	if err := s.service.SaveSiteSettings(c.Request.Context(), settings); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}
