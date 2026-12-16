package httpapi

import (
	"context"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

func (s *Server) auditAdmin() gin.HandlerFunc {
	return s.auditMutations(false)
}

func (s *Server) auditPortal() gin.HandlerFunc {
	return s.auditMutations(true)
}

func (s *Server) auditMutations(portal bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := getPrincipal(c)
		c.Next()
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			return
		}
		path := c.Request.URL.Path
		if len(path) > 1024 {
			path = path[:1024]
		}
		peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			peer = c.Request.RemoteAddr
		}
		if len(peer) > 64 {
			peer = peer[:64]
		}
		userAgent := c.GetHeader("User-Agent")
		if len(userAgent) > 512 {
			userAgent = userAgent[:512]
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
		defer cancel()
		actor := principal.ID
		if portal {
			actor = principal.Kind + ":" + principal.ID
		}
		err = s.service.RecordAuditLog(ctx, master.AuditLog{
			Actor: actor, Method: c.Request.Method, Path: path, IP: peer, UserAgent: userAgent, Status: c.Writer.Status(),
		})
		if err != nil {
			log.Printf("record mutation audit log: %v", err)
		}
	}
}

func (s *Server) auditLogs(c *gin.Context) {
	offset := 0
	if value := c.Query("offset"); value != "" {
		var err error
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 {
			writeError(c, master.ErrInvalid)
			return
		}
	}
	actor := c.Query("actor")
	if len(actor) > 63 {
		writeError(c, master.ErrInvalid)
		return
	}
	rows, err := s.service.AuditLogs(c.Request.Context(), actor, 100, offset)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) clearAuditLogs(c *gin.Context) {
	if err := s.service.ClearAuditLogs(c.Request.Context()); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
