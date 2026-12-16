package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) resources(c *gin.Context) {
	rows, err := s.service.Resources(c.Request.Context(), c.Param("kind"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}
func (s *Server) saveResource(c *gin.Context, create bool) {
	var input map[string]any
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	row, err := s.service.SaveResource(c.Request.Context(), c.Param("kind"), c.Param("id"), input, create)
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	writeBusinessJSON(c, status, row)
}
func (s *Server) addResource(c *gin.Context)    { s.saveResource(c, true) }
func (s *Server) updateResource(c *gin.Context) { s.saveResource(c, false) }
func (s *Server) deleteResource(c *gin.Context) {
	if err := s.service.DeleteResource(c.Request.Context(), c.Param("kind"), c.Param("id")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) batchResources(c *gin.Context) {
	var input map[string]any
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	rows, err := s.service.BatchIPResources(c.Request.Context(), c.Param("kind"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusCreated, rows)
}
