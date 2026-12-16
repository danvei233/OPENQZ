package httpapi

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"openqz/domain"
	"openqz/internal/master"
	"strconv"
)

func (s *Server) availableInstancePorts(c *gin.Context) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "5"))
	if err != nil || limit < 1 || limit > 20 {
		apiFailure(c, 400, "INVALID_FIELD", "字段 limit：请填写 1 到 20 之间的整数。")
		return
	}
	result, err := s.service.AvailableInstancePorts(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Query("keyword"), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, result)
}

func (s *Server) instanceNetworkRules(c *gin.Context) {
	result, err := s.service.InstanceNetworkRules(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	if rules, ok := result["rules"].([]master.InstanceNetworkRule); ok {
		for i := range rules {
			rules[i].Message = domain.Message(rules[i].Message)
		}
	}
	writeBusinessJSON(c, http.StatusOK, result)
}
func (s *Server) addInstanceNetworkRule(c *gin.Context) {
	var rule master.NetworkRule
	if !bindJSON(c, &rule) {
		return
	}
	result, err := s.service.AddInstanceNetworkRule(c.Request.Context(), getPrincipal(c), c.Param("id"), rule)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, result)
}
func (s *Server) removeInstanceNetworkRule(c *gin.Context) {
	result, err := s.service.RemoveInstanceNetworkRule(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Param("ruleId"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, result)
}

func (s *Server) reapplyInstanceNetworkRule(c *gin.Context) {
	var request struct {
		SourcePort string `json:"sourcePort"`
	}
	if !bindJSON(c, &request) {
		return
	}
	result, err := s.service.ReapplyInstanceNetworkRule(c.Request.Context(), getPrincipal(c), c.Param("id"), c.Param("ruleId"), request.SourcePort)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, result)
}

func (s *Server) reapplyNodeNetworkRules(c *gin.Context) {
	result, err := s.service.ReapplyNodeNetworkRules(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, result)
}
