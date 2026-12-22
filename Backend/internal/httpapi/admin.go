package httpapi

import (
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

const adminNodeCredentialsPath = "/nodes/:id/credentials"

func (s *Server) authorizeAdmin(workspace []workspaceRoute) gin.HandlerFunc {
	type routeKey struct{ method, path string }
	permissions := make(map[routeKey]string, len(workspace))
	for _, route := range workspace {
		permissions[routeKey{route.method, route.path}] = route.permission
	}
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.FullPath(), "/api/v1/admin")
		principal := getPrincipal(c)
		key := routeKey{c.Request.Method, path}
		permission, workspaceRoute := permissions[key]
		if workspaceRoute {
			c.Header("Cache-Control", "no-store")
		}
		if principal.Kind == master.AdminEmbedPrincipal {
			if !workspaceRoute || c.Param("id") != principal.InstanceID {
				apiFailure(c, http.StatusForbidden, "FORBIDDEN", "嵌入会话只允许访问当前实例的工作区")
				return
			}
		}
		if path == "/logout" || path == "/me" || path == "/me/password" || path == "/permissions" {
			c.Next()
			return
		}
		if !workspaceRoute {
			resource, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
			if resource == "system-update" {
				resource = "settings"
			}
			permission = resource + ".read"
			if c.Request.Method != http.MethodGet && resource != "tasks" {
				permission = resource + ".write"
			}
			if hostPermission := controllerPermission(path, c.Request.Method); hostPermission != "" {
				permission = hostPermission
			}
			switch key {
			case routeKey{http.MethodGet, adminNodeCredentialsPath}:
				permission = "nodes.write"
			case routeKey{http.MethodPost, "/instances/:id/embed-session"}:
				permission = adminEmbedPermission
			}
		}
		effective, err := s.service.EffectivePermissions(c.Request.Context(), principal.ID)
		if err != nil {
			writeError(c, err)
			c.Abort()
			return
		}
		if !effective[permission] || (path == "/resources/lines/:id/images" && !effective["nodes.read"]) || (principal.Kind == master.AdminEmbedPrincipal && !effective[adminEmbedPermission]) {
			apiFailure(c, http.StatusForbidden, "FORBIDDEN", "当前账号没有此操作权限")
			return
		}
		c.Next()
	}
}
func (s *Server) changeAdminPassword(c *gin.Context) {
	var input struct {
		OldPassword string `json:"oldPassword" binding:"required,max=72"`
		NewPassword string `json:"newPassword" binding:"required,min=8,max=72"`
	}
	if !bindJSON(c, &input) {
		return
	}
	err := s.service.ChangeAdminPassword(c.Request.Context(), getPrincipal(c).ID, input.OldPassword, input.NewPassword)
	if errors.Is(err, master.ErrPasswordMismatch) {
		apiFailure(c, http.StatusBadRequest, "PASSWORD_MISMATCH", err.Error())
		return
	}
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) me(c *gin.Context) {
	username := getPrincipal(c).ID
	admin, err := s.service.Admin(c.Request.Context(), username)
	if err != nil {
		writeError(c, err)
		return
	}
	effective, err := s.service.EffectivePermissions(c.Request.Context(), username)
	if err != nil {
		writeError(c, err)
		return
	}
	keys := make([]string, 0, len(effective))
	for key := range effective {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	writeBusinessJSON(c, http.StatusOK, struct {
		master.Admin
		EffectivePermissions []string `json:"effectivePermissions"`
	}{Admin: admin, EffectivePermissions: keys})
}
func (s *Server) permissions(c *gin.Context) { c.JSON(http.StatusOK, master.Permissions) }
func (s *Server) admins(c *gin.Context) {
	rows, err := s.service.Admins(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

type adminInput struct {
	Username    string   `json:"username"`
	DisplayName string   `json:"displayName" binding:"required,max=160"`
	Password    string   `json:"password"`
	Disabled    bool     `json:"disabled"`
	Super       bool     `json:"super"`
	RoleIDs     []string `json:"roleIds"`
	Permissions []string `json:"permissions"`
}

func (s *Server) saveAdmin(c *gin.Context, create bool) {
	var input adminInput
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	if !create {
		input.Username = c.Param("username")
	}
	row, err := s.service.SaveAdmin(c.Request.Context(), getPrincipal(c).ID, master.Admin{Username: input.Username, DisplayName: input.DisplayName, Disabled: input.Disabled, Super: input.Super, RoleIDs: input.RoleIDs, Permissions: input.Permissions}, input.Password, create)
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
func (s *Server) addAdmin(c *gin.Context)    { s.saveAdmin(c, true) }
func (s *Server) updateAdmin(c *gin.Context) { s.saveAdmin(c, false) }
func (s *Server) deleteAdmin(c *gin.Context) {
	if err := s.service.DeleteAdmin(c.Request.Context(), getPrincipal(c).ID, c.Param("username")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) roles(c *gin.Context) {
	rows, err := s.service.Roles(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

type roleInput struct {
	Name        string   `json:"name" binding:"required,max=100"`
	Description string   `json:"description" binding:"max=512"`
	Permissions []string `json:"permissions"`
}

func (s *Server) saveRole(c *gin.Context, create bool) {
	var input roleInput
	if !bindJSON(c, &input) {
		return
	}
	row, err := s.service.SaveRole(c.Request.Context(), getPrincipal(c).ID, master.Role{ID: c.Param("id"), Name: input.Name, Description: input.Description, Permissions: input.Permissions}, create)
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
func (s *Server) addRole(c *gin.Context)    { s.saveRole(c, true) }
func (s *Server) updateRole(c *gin.Context) { s.saveRole(c, false) }
func (s *Server) deleteRole(c *gin.Context) {
	if err := s.service.DeleteRole(c.Request.Context(), getPrincipal(c).ID, c.Param("id")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) nodeCredentials(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	apiKey, err := s.service.NodeAPIKey(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"apiKey": apiKey})
}
func (s *Server) updateNode(c *gin.Context) {
	var input struct {
		Name    string         `json:"name" binding:"required,max=100"`
		Type    string         `json:"type" binding:"required,oneof=kvm hyperv"`
		URL     string         `json:"url" binding:"required,max=512"`
		APIKey  string         `json:"apiKey" binding:"max=512"`
		Options map[string]any `json:"options"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	row, err := s.service.UpdateNode(c.Request.Context(), master.Node{ID: c.Param("id"), Name: input.Name, Type: input.Type, URL: input.URL, APIKey: input.APIKey, Options: input.Options})
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, row)
}
func (s *Server) deleteNode(c *gin.Context) {
	if err := s.service.DeleteNode(c.Request.Context(), c.Param("id")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
func (s *Server) updateCustomer(c *gin.Context) {
	var input struct {
		Username             string `json:"username" binding:"max=63"`
		DisplayName          string `json:"displayName" binding:"required,max=160"`
		Password             string `json:"password"`
		Disabled             bool   `json:"disabled"`
		DisableInstanceLogin bool   `json:"disableInstanceLogin"`
	}
	if !bindJSON(c, &input) {
		return
	}
	row, err := s.service.UpdateCustomer(c.Request.Context(), master.Customer{ID: c.Param("id"), Username: input.Username, DisplayName: input.DisplayName, Disabled: input.Disabled, DisableInstanceLogin: input.DisableInstanceLogin}, input.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, row)
}
func (s *Server) deleteCustomer(c *gin.Context) {
	if err := s.service.DeleteCustomer(c.Request.Context(), c.Param("id")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
