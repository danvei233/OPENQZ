package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

func (s *Server) bindInstanceController(c *gin.Context) {
	var input struct {
		HostID     int64 `json:"hostId" binding:"required,min=1"`
		InstanceID int64 `json:"instanceId" binding:"required,min=1"`
	}
	if !bindJSON(c, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
	defer cancel()
	instance, err := s.service.BindInstanceController(ctx, c.Param("id"), input.HostID, input.InstanceID)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, instance)
}

func (s *Server) updateInstance(c *gin.Context) {
	var input struct {
		Remark string `json:"remark" binding:"max=512"`
	}
	if !bindJSON(c, &input) {
		return
	}
	instance, err := s.service.UpdateInstanceRemark(c.Request.Context(), c.Param("id"), input.Remark)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, instance)
}

func (s *Server) updateInstanceConfig(c *gin.Context) {
	var input struct {
		CPU             int            `json:"cpu" binding:"required,min=1,max=256"`
		MemoryMB        int            `json:"memoryMB" binding:"required,min=128,max=2097152"`
		DiskGB          *int           `json:"diskGB" binding:"required,min=0,max=131072"`
		PortLimit       *int           `json:"portLimit" binding:"omitempty,min=0,max=65535"`
		DomainLimit     *int           `json:"domainLimit" binding:"omitempty,min=0,max=10000"`
		FirewallEnabled *bool          `json:"firewallEnabled"`
		Configuration   map[string]any `json:"configuration"`
	}
	if !bindJSON(c, &input) {
		return
	}
	task, err := s.service.ManageInstance(c.Request.Context(), c.Param("id"), master.Operation{Action: "update", CPU: input.CPU, MemoryMB: input.MemoryMB, DiskGB: *input.DiskGB, PortLimit: input.PortLimit, DomainLimit: input.DomainLimit, FirewallEnabled: input.FirewallEnabled, Configuration: input.Configuration})
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) deleteInstance(c *gin.Context) {
	task, err := s.service.ManageInstance(c.Request.Context(), c.Param("id"), master.Operation{Action: "delete"})
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}
