package httpapi

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"openqz/domain"
	"openqz/internal/hostcontrol"
)

func (s *Server) certificateRoutes(admin *gin.RouterGroup) {
	service := s.config.Certificates
	if service == nil {
		return
	}
	group := admin.Group("/managed-hosts/certificates")
	group.GET("", func(c *gin.Context) {
		user, e := s.service.Admin(c.Request.Context(), getPrincipal(c).ID)
		if e != nil {
			writeError(c, e)
			return
		}
		view, e := service.View()
		if !user.Super {
			view.Email = ""
			view.Command = ""
			view.Configured = nil
		}
		hostReply(c, http.StatusOK, struct {
			hostcontrol.CertificateView
			CanConfigure bool `json:"canConfigure"`
		}{view, user.Super}, e)
	})
	group.PUT("/issuer", func(c *gin.Context) {
		user, e := s.service.Admin(c.Request.Context(), getPrincipal(c).ID)
		if e != nil {
			writeError(c, e)
			return
		}
		if !user.Super {
			writeError(c, domain.ErrForbidden)
			return
		}
		var input struct {
			Revision string `json:"revision"`
			hostcontrol.CertificateIssuer
		}
		if readHostInput(c, &input) {
			hostReply(c, http.StatusNoContent, nil, service.SetIssuer(input.Revision, input.CertificateIssuer))
		}
	})
	group.PUT("/:host", func(c *gin.Context) {
		var input struct {
			Revision string `json:"revision"`
			hostcontrol.CertificateBinding
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			e := s.config.HostControl.CheckHost(c.Request.Context(), id)
			if e == nil {
				e = service.Bind(input.Revision, id, input.CertificateBinding)
			}
			hostReply(c, http.StatusNoContent, nil, e)
		}
	})
	group.POST("/:host/distribute", func(c *gin.Context) {
		var input struct {
			Revision string `json:"revision"`
		}
		if id, ok := hostParam(c, "host"); ok && readHostInput(c, &input) {
			hostReply(c, http.StatusAccepted, gin.H{"queued": true}, service.Queue(id, input.Revision))
		}
	})
}
