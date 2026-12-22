package httpapi

import (
	"encoding/json"
	"errors"

	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"openqz/internal/hostcontrol"
	"openqz/internal/lightboat"
	"openqz/internal/master"
	"openqz/internal/qz"
	"openqz/internal/updater"
)

type Config struct {
	Updater               *updater.Manager
	Lightboat             *lightboat.Service
	LightboatKey          string
	CallbackPublicKey     []byte
	CallbackMaxSkew       time.Duration
	Now                   func() time.Time
	SiteImageDir          string
	HostControl           *hostcontrol.Service
	HostHub               *hostcontrol.Hub
	Certificates          *hostcontrol.Certificates
	VNCGatewayURL         string
	VNCGatewaySecret      string
	VNCRelayListenAddress string
	VNCRelayAdvertiseHost string
}

type Server struct {
	service        *master.Service
	config         Config
	panels         panelSessions
	consoleTickets consoleTicketStore
	remote         remoteStore
}

type contextKey string

const principalKey contextKey = "openqz.principal"

func New(service *master.Service, config Config) http.Handler {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.CallbackMaxSkew <= 0 {
		config.CallbackMaxSkew = 5 * time.Minute
	}
	if len(config.CallbackPublicKey) == 0 {
		config.CallbackPublicKey = qz.LegacyCallbackPublicKey()
	}
	if config.SiteImageDir == "" {
		config.SiteImageDir = "./uploads/site"
	}
	server := &Server{service: service, config: config, panels: panelSessions{entries: make(map[string]panelSession)}}
	router := gin.New()
	router.Use(gin.Recovery(), server.limitBody())
	server.lightboatRoutes(router)
	router.NoRoute(func(c *gin.Context) {
		apiFailure(c, http.StatusNotFound, "ROUTE_NOT_FOUND", "接口未找到")
	})

	router.POST(qz.CallbackPath, server.legacyCallback)
	router.POST("/api/callback", server.legacyCallback)
	router.POST("/api/Callback/index", server.legacyCallback)

	router.POST("/api/v1/admin/login", server.loginAdmin)
	router.POST("/api/v1/portal/login", server.loginPortal)
	router.POST("/api/v1/portal/register", server.registerCustomer)
	router.POST("/api/v1/internal/vnc/sessions/:ticket/redeem", server.redeemConsoleSession)
	router.POST("/api/v1/remote/prepare", server.prepareRemote)
	router.GET("/api/v1/remote/socket", server.relayRemote)
	router.GET("/api/v1/controller/remote", server.reverseRemote)
	router.GET("/api/v1/site", server.siteSettings)
	router.GET("/api/v1/site-images/:name", server.siteImage)

	admin := router.Group("/api/v1/admin")
	workspaceRoutes := server.instanceWorkspaceRoutes()
	admin.Use(server.authenticate("admin", master.AdminEmbedPrincipal), server.auditAdmin(), server.resolveBusinessParams, server.authorizeAdmin(workspaceRoutes))
	admin.POST("/logout", server.logout)
	admin.GET("/me", server.me)
	admin.PUT("/me/password", server.changeAdminPassword)
	admin.GET("/permissions", server.permissions)
	admin.GET("/audit-logs", server.auditLogs)
	admin.DELETE("/audit-logs", server.clearAuditLogs)
	admin.GET("/admins", server.admins)
	admin.GET("/admins/recycle", server.archivedAdmins)
	admin.POST("/admins", server.addAdmin)
	admin.PUT("/admins/:username", server.updateAdmin)
	admin.DELETE("/admins/:username", server.deleteAdmin)
	admin.POST("/admins/:username/restore", server.restoreAdmin)
	admin.DELETE("/admins/:username/purge", server.purgeAdmin)
	admin.GET("/roles", server.roles)
	admin.GET("/roles/recycle", server.archivedRoles)
	admin.POST("/roles", server.addRole)
	admin.PUT("/roles/:id", server.updateRole)
	admin.DELETE("/roles/:id", server.deleteRole)
	admin.POST("/roles/:id/restore", server.restoreRole)
	admin.DELETE("/roles/:id/purge", server.purgeRole)
	admin.GET("/nodes", server.nodes)
	admin.POST("/nodes", server.addNode)
	admin.GET(adminNodeCredentialsPath, server.nodeCredentials)
	admin.GET("/nodes/:id/monitor", server.nodeMonitor)
	admin.GET("/nodes/:id/network-monitor", server.nodeNetworkMonitor)
	admin.POST("/nodes/:id/network-rules/reapply", server.reapplyNodeNetworkRules)
	admin.PUT("/nodes/:id", server.updateNode)
	admin.DELETE("/nodes/:id", server.deleteNode)
	admin.GET("/customers", server.customers)
	admin.POST("/customers", server.addCustomer)
	admin.PUT("/customers/:id", server.updateCustomer)
	admin.DELETE("/customers/:id", server.deleteCustomer)
	admin.GET("/resources/:kind", server.resources)
	admin.GET("/resources/lines/:id/images", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if server.config.Lightboat == nil {
			c.JSON(503, gin.H{"error": "线路调度服务不可用"})
			return
		}
		data, err := server.config.Lightboat.InspectLine(c.Request.Context(), c.Param("id"))
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(200, data)
	})
	admin.POST("/resources/:kind", server.addResource)
	admin.POST("/resources/:kind/batch", server.batchResources)
	admin.PUT("/resources/:kind/:id", server.updateResource)
	admin.DELETE("/resources/:kind/:id", server.deleteResource)
	admin.GET("/settings/expiry", server.expirySettings)
	admin.PUT("/settings/expiry", server.saveExpirySettings)
	admin.GET("/settings/site", server.siteSettings)
	admin.GET("/system-update", server.systemUpdate)
	for _, action := range []string{"check", "settings", "enroll", "install", "rollback"} {
		admin.POST("/system-update/"+action, server.systemUpdate)
	}
	admin.PUT("/settings/site", server.saveSiteSettings)
	admin.GET("/settings/lightboat", server.lightboatSettings)
	admin.PUT("/settings/lightboat", server.lightboatSettings)
	admin.POST("/settings/site-images", server.uploadSiteImage)
	admin.GET("/instances", server.instances)
	admin.GET("/instances/network-candidates", server.provisioningNetworkCandidates)
	admin.POST("/instances", server.createInstance)
	admin.POST("/instances/:id/embed-session", server.issueAdminEmbedSession)
	for _, route := range workspaceRoutes {
		admin.Handle(route.method, route.path, route.handler)
	}
	admin.GET("/instances/:id/network", server.instanceNetwork)
	admin.POST("/instances/:id/network/reset", server.resetInstanceNetwork)
	admin.POST("/instances/:id/network/ips", server.changeInstanceIP)
	admin.POST("/instances/:id/network/rules/:ruleId/reapply", server.reapplyInstanceNetworkRule)
	admin.PUT("/instances/:id", server.updateInstance)
	admin.PUT("/instances/:id/config", server.updateInstanceConfig)
	admin.PUT("/instances/:id/controller", server.bindInstanceController)
	admin.PUT("/instances/:id/recovery-limits", server.setRecoveryPointLimits)
	admin.DELETE("/instances/:id", server.deleteInstance)
	admin.PUT("/instances/:id/expiry", server.setInstanceExpiry)
	admin.POST("/instances/:id/expiry/release", server.releaseInstanceExpiry)
	admin.POST("/instances/:id/assignment", server.assign)
	admin.POST("/instances/:id/migration", server.migrateInstance)
	admin.POST("/instances/:id/migration/cancel", server.cancelMigration)
	admin.GET("/tasks", server.adminTasks)
	server.controllerRoutes(router, admin)

	portal := router.Group("/api/v1/portal")
	portal.Use(server.authenticate("customer", "instance"), server.auditPortal(), server.resolveBusinessParams)
	portal.POST("/logout", server.logout)
	portal.GET("/instances", server.instances)
	portal.GET("/instances/:id", server.instance)
	portal.GET("/instances/:id/images", server.portalImages)
	portal.POST("/instances/:id/actions", server.portalAction)
	portal.GET("/instances/:id/tasks", server.instanceTasks)
	portal.GET("/instances/:id/network/rules", server.instanceNetworkRules)
	portal.GET("/instances/:id/network/ports/available", server.availableInstancePorts)
	portal.POST("/instances/:id/network/rules", server.addInstanceNetworkRule)
	portal.DELETE("/instances/:id/network/rules/:ruleId", server.removeInstanceNetworkRule)
	portal.GET("/instances/:id/monitor", server.portalMonitor)
	portal.POST("/instances/:id/guest/terminal", server.portalGuestTerminal)
	portal.POST("/instances/:id/guest/grow-root", server.portalGuestGrowRoot)
	portal.GET("/instances/:id/guest", server.portalGuestStatus)
	portal.GET("/instances/:id/guest/failover", server.portalGuestFailover)
	portal.PUT("/instances/:id/guest/failover", server.portalSetGuestFailover)
	portal.GET("/instances/:id/thumbnail", server.portalThumbnail)
	portal.GET("/instances/:id/history/:metric", server.portalMonitorHistory)
	portal.GET("/instances/:id/vnc", server.portalVNC)
	portal.POST("/instances/:id/remote/:kind", server.launchRemote)
	portal.GET("/instances/:id/vnc/session", server.issueConsoleSession)
	portal.GET("/instances/:id/isos", server.portalISOList)
	portal.POST("/instances/:id/iso", server.portalISOMount)
	portal.POST("/instances/:id/boot-order", server.portalBootOrder)
	portal.POST("/instances/:id/system-password", server.portalSystemPassword)
	portal.POST("/instances/:id/panel-password", server.portalPanelPassword)
	portal.GET("/instances/:id/credentials", server.instanceCredentials)
	portal.POST("/instances/:id/sync-time", server.portalSyncTime)
	portal.GET("/instances/:id/recovery-points/:kind", server.recoveryPoints)
	portal.POST("/instances/:id/recovery-points/:kind", server.createRecoveryPoint)
	portal.POST("/instances/:id/recovery-points/:kind/:pointId/restore", server.restoreRecoveryPoint)
	portal.PUT("/instances/:id/recovery-points/:kind/:pointId", server.labelRecoveryPoint)
	portal.DELETE("/instances/:id/recovery-points/:kind/:pointId", server.removeRecoveryPoint)

	return router
}

func (s *Server) limitBody() gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := int64(1 << 20)
		if c.Request.URL.Path == "/api/v1/admin/settings/site-images" {
			limit = 6 << 20
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

func (s *Server) authenticate(allowed ...string) gin.HandlerFunc {
	roles := make(map[string]struct{}, len(allowed))
	for _, role := range allowed {
		roles[role] = struct{}{}
	}
	return func(c *gin.Context) {
		const prefix = "Bearer "
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, prefix) {
			apiFailure(c, http.StatusUnauthorized, "SESSION_REQUIRED", "需要登录")
			return
		}
		principal, err := s.service.Session(c.Request.Context(), strings.TrimSpace(strings.TrimPrefix(header, prefix)))
		if err != nil {
			if !errors.Is(err, master.ErrUnauthorized) {
				writeError(c, err)
				return
			}
			apiFailure(c, http.StatusUnauthorized, "SESSION_EXPIRED", "登录已失效，请重新登录")
			return
		}
		if _, ok := roles[principal.Kind]; !ok {
			apiFailure(c, http.StatusForbidden, "FORBIDDEN", "当前账号没有此操作权限")
			return
		}
		c.Set(string(principalKey), principal)
		c.Next()
	}
}

func (s *Server) loginAdmin(c *gin.Context) {
	var input struct {
		Username string `json:"username" binding:"required,max=63"`
		Password string `json:"password" binding:"required,max=128"`
	}
	if !bindJSON(c, &input) {
		return
	}
	token, err := s.service.LoginAdmin(c.Request.Context(), input.Username, input.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (s *Server) loginPortal(c *gin.Context) {
	var input struct {
		Mode     string `json:"mode" binding:"required,oneof=customer instance"`
		Username string `json:"username" binding:"required,max=160"`
		Password string `json:"password" binding:"required,max=128"`
	}
	if !bindJSON(c, &input) {
		return
	}
	token, err := s.service.LoginPortal(c.Request.Context(), input.Mode, input.Username, input.Password)
	if errors.Is(err, master.ErrUnauthorized) {
		hint := "客户登录失败，请核对客户账号、密码及账号状态。"
		if input.Mode == "instance" {
			hint = "实例登录失败，请核对实例名称、面板密码及实例登录权限。"
		}
		apiFailure(c, 401, "AUTH_FAILED", hint)
		return
	}
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (s *Server) logout(c *gin.Context) {
	token := strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "))
	if err := s.service.Logout(c.Request.Context(), token); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) nodes(c *gin.Context) {
	rows, err := s.service.Nodes(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) addNode(c *gin.Context) {
	var input struct {
		Name    string         `json:"name" binding:"required,max=100"`
		Type    string         `json:"type" binding:"required,oneof=kvm hyperv"`
		URL     string         `json:"url" binding:"required,max=512"`
		APIKey  string         `json:"apiKey" binding:"required,max=512"`
		Options map[string]any `json:"options"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	row, err := s.service.AddNode(c.Request.Context(), master.Node{
		Name: input.Name, Type: input.Type, URL: input.URL, APIKey: input.APIKey, Options: input.Options,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusCreated, row)
}

func (s *Server) customers(c *gin.Context) {
	rows, err := s.service.Customers(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) addCustomer(c *gin.Context) {
	var input struct {
		Username    string `json:"username" binding:"required,max=63"`
		DisplayName string `json:"displayName" binding:"required,max=160"`
		Password    string `json:"password" binding:"required,max=128"`
	}
	if !bindJSON(c, &input) {
		return
	}
	customer, err := s.service.AddCustomer(c.Request.Context(), input.Username, input.DisplayName, input.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusCreated, customer)
}

func (s *Server) expirySettings(c *gin.Context) {
	settings, err := s.service.GetExpirySettings(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, struct {
		master.ExpirySettings
		Guard master.ExpiryGuard `json:"guard"`
	}{settings, s.service.ExpiryGuard})
}

func (s *Server) saveExpirySettings(c *gin.Context) {
	var settings master.ExpirySettings
	if !s.bindBusinessJSON(c, &settings) {
		return
	}
	if settings.Rules == nil {
		settings.Rules = []master.ExpiryRule{}
	}
	if err := s.service.SaveExpirySettings(c.Request.Context(), settings); err != nil {
		writeError(c, err)
		return
	}
	s.expirySettings(c)
}

func (s *Server) setInstanceExpiry(c *gin.Context) {
	var input struct {
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if !bindJSON(c, &input) {
		return
	}
	if err := s.service.SetInstanceExpiry(c.Request.Context(), getPrincipal(c), c.Param("id"), input.ExpiresAt); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) releaseInstanceExpiry(c *gin.Context) {
	if err := s.service.ReleaseExpiry(c.Request.Context(), getPrincipal(c), c.Param("id")); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) instances(c *gin.Context) {
	principal := getPrincipal(c)
	rows, err := s.service.Instances(c.Request.Context(), principal)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) createInstance(c *gin.Context) {
	var input struct {
		ControllerHostID  int64                     `json:"controllerHostId" binding:"min=0"`
		StoragePoolID     int64                     `json:"storagePoolId" binding:"min=0"`
		NetworkID         int64                     `json:"networkId" binding:"min=0"`
		Name              string                    `json:"name" binding:"required,max=63"`
		Remark            string                    `json:"remark" binding:"max=500"`
		NodeID            string                    `json:"nodeId" binding:"required,max=32"`
		OS                string                    `json:"os" binding:"required,max=160"`
		OSType            string                    `json:"osType" binding:"required,oneof=windows centos ubuntu debian"`
		OSPassword        string                    `json:"osPassword" binding:"required,max=128"`
		PanelPassword     string                    `json:"panelPassword" binding:"required,max=72"`
		CPU               int                       `json:"cpu" binding:"required,min=1,max=256"`
		MemoryMB          int                       `json:"memoryMB" binding:"required,min=128,max=2097152"`
		DiskGB            *int                      `json:"diskGB" binding:"required,min=0,max=131072"`
		SnapshotLimit     int                       `json:"snapshotLimit" binding:"min=0,max=1000"`
		BackupLimit       int                       `json:"backupLimit" binding:"min=0,max=1000"`
		PortLimit         int                       `json:"portLimit" binding:"min=0,max=65535"`
		DomainLimit       int                       `json:"domainLimit" binding:"min=0,max=10000"`
		ReinstallLimit    *int                      `json:"reinstallLimit" binding:"omitempty,min=0,max=1000"`
		FirewallEnabled   bool                      `json:"firewallEnabled"`
		Network           map[string]any            `json:"network"`
		NetworkAllocation *master.NetworkAllocation `json:"networkAllocation"`
		Configuration     map[string]any            `json:"configuration"`
		ExpiresAt         *time.Time                `json:"expiresAt"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	if input.ControllerHostID > 0 {
		if s.config.HostHub == nil {
			apiFailure(c, 409, "CONTROLLER_UNAVAILABLE", "开通实例需要控制器连接服务，请联系管理员启用。")
			return
		}
		perms, err := s.service.EffectivePermissions(c.Request.Context(), getPrincipal(c).ID)
		if err != nil || !perms["nodes.write"] {
			writeError(c, master.ErrForbidden)
			return
		}
		if input.NetworkAllocation != nil && (input.NetworkID == 0 || input.NetworkAllocation.PublicIPCount != nil) {
			apiFailure(c, 400, "INVALID_FIELD", "新控制器开通实例时请指定 networkId，并移除 networkAllocation.publicIPCount。")
			return
		}
	}
	instance := master.Instance{
		ControllerHostID: input.ControllerHostID, StoragePoolID: input.StoragePoolID, NetworkID: input.NetworkID,
		Name: input.Name, Remark: input.Remark, NodeID: input.NodeID, OS: input.OS, OSType: input.OSType,
		CPU: input.CPU, MemoryMB: input.MemoryMB, DiskGB: *input.DiskGB, SnapshotLimit: input.SnapshotLimit, BackupLimit: input.BackupLimit, PortLimit: input.PortLimit, DomainLimit: input.DomainLimit, FirewallEnabled: input.FirewallEnabled, Network: input.Network, Configuration: input.Configuration, ExpiresAt: input.ExpiresAt,
		ReinstallLimit: input.ReinstallLimit,
	}
	var task master.Task
	var err error
	if input.NetworkAllocation == nil {
		task, err = s.service.Create(c.Request.Context(), instance, input.OSPassword, input.PanelPassword)
	} else {
		task, err = s.service.CreateWithNetworkAllocation(c.Request.Context(), instance, input.OSPassword, input.PanelPassword, *input.NetworkAllocation)
	}
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) provisioningNetworkCandidates(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	nodeID, err := s.service.ResolveID(c.Request.Context(), "node", c.Query("nodeId"))
	if err != nil {
		writeError(c, err)
		return
	}
	var candidates master.ProvisioningNetworkCandidates
	if c.Query("hostId") != "" || c.Query("networkId") != "" {
		perms, e := s.service.EffectivePermissions(c.Request.Context(), getPrincipal(c).ID)
		if e != nil || !perms["nodes.read"] {
			writeError(c, master.ErrForbidden)
			return
		}
		host, _ := strconv.ParseInt(c.Query("hostId"), 10, 64)
		network, _ := strconv.ParseInt(c.Query("networkId"), 10, 64)
		candidates, err = s.service.ManagedCandidates(c.Request.Context(), nodeID, host, network)
	} else {
		candidates, err = s.service.ProvisioningNetworkCandidates(c.Request.Context(), nodeID)
	}
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, candidates)
}

func (s *Server) instance(c *gin.Context) {
	principal := getPrincipal(c)
	c.Header("Cache-Control", "no-store")
	read := s.service.Refresh
	if c.Query("view") == "snapshot" {
		read = s.service.InstanceSnapshot
	}
	row, err := read(c.Request.Context(), principal, c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	console, err := s.service.PortalConsole(c.Request.Context(), row)
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, struct {
		master.Instance
		Network     map[string]any        `json:"network,omitempty"`
		VirtualType string                `json:"virtualType"`
		Console     master.ConsoleDetails `json:"console"`
	}{Instance: row, Network: portalNetwork(row.Network), VirtualType: console.VirtualType, Console: console})
}

func (s *Server) assign(c *gin.Context) {
	var input struct {
		CustomerID string `json:"customerId"`
	}
	if !s.bindBusinessJSON(c, &input) {
		return
	}
	if err := s.service.Assign(c.Request.Context(), c.Param("id"), input.CustomerID); err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, gin.H{"customerId": input.CustomerID})
}

func (s *Server) adminAction(c *gin.Context) {
	s.action(c, getPrincipal(c))
}

func (s *Server) portalAction(c *gin.Context) {
	s.action(c, getPrincipal(c))
}

func (s *Server) action(c *gin.Context, principal master.Principal) {
	var input struct {
		Action     string `json:"action" binding:"required,oneof=start stop restart reinstall poweroff lock unlock recreate"`
		OS         string `json:"os"`
		OSType     string `json:"osType"`
		OSPassword string `json:"osPassword"`
	}
	if !bindJSON(c, &input) {
		return
	}
	task, err := s.service.Act(c.Request.Context(), principal, c.Param("id"), master.Operation{
		Action: input.Action, OS: input.OS, OSType: input.OSType, Password: input.OSPassword,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusAccepted, task)
}

func (s *Server) adminTasks(c *gin.Context) {
	rows, err := s.service.Tasks(c.Request.Context(), getPrincipal(c), "")
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) instanceTasks(c *gin.Context) {
	rows, err := s.service.Tasks(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeBusinessJSON(c, http.StatusOK, rows)
}

func (s *Server) legacyCallback(c *gin.Context) {
	input, err := readLegacyCallback(c.Request)
	if err != nil {
		apiFailure(c, http.StatusBadRequest, "INVALID_RECEIPT", "回执报文格式无效")
		return
	}
	timestamp, err := strconv.ParseInt(input.Timestamp, 10, 64)
	if err != nil || timestamp == 0 || absDuration(s.config.Now().Sub(time.Unix(timestamp, 0))) > s.config.CallbackMaxSkew {
		apiFailure(c, http.StatusUnauthorized, "INVALID_RECEIPT_TIME", "回执时间戳无效或已过期")
		return
	}
	if err := qz.VerifyCallbackSignature(s.config.CallbackPublicKey, input.Timestamp, input.Sign); err != nil {
		apiFailure(c, http.StatusUnauthorized, "INVALID_RECEIPT_SIGNATURE", "回执签名无效")
		return
	}
	var payload struct {
		Code     json.RawMessage `json:"code"`
		Msg      string          `json:"msg"`
		State    json.RawMessage `json:"state"`
		Step     json.RawMessage `json:"step"`
		Total    json.RawMessage `json:"total"`
		Progress json.RawMessage `json:"progress"`
		Speed    json.RawMessage `json:"speed"`
	}
	if len(input.Data) == 0 || json.Unmarshal(input.Data, &payload) != nil {
		apiFailure(c, http.StatusBadRequest, "INVALID_RECEIPT_DATA", "回执 data 字段无效")
		return
	}
	action := ""
	switch input.Action {
	case "create_vps", "recreate_vps", "create":
		action = "create"
	case "update_vps":
		action = "update"
	case "remove_vps":
		action = "delete"
	case "reinstall":
		action = "reinstall"
	case "create_snapshot", "restore_snapshot", "remove_snapshot", "create_backup", "restore_backup", "remove_backup", "migrate":
		action = input.Action
	default:
		apiFailure(c, http.StatusBadRequest, "INVALID_RECEIPT_ACTION", "回执操作类型无效")
		return
	}
	if input.CallbackParam == "" {
		apiFailure(c, http.StatusBadRequest, "MISSING_RECEIPT_TASK", "缺少回执任务 ID")
		return
	}
	migrationState := payload.State
	if len(input.State) > 0 {
		migrationState = input.State
	}
	if action == "migrate" && callbackCode(migrationState) == 2 {
		message := payload.Msg
		if callbackCode(payload.Step) == 2 && len(payload.Total) > 0 {
			message = fmt.Sprintf("正在下载文件，%s/%s GB，%s MB/s", strings.Trim(string(payload.Progress), `"`), strings.Trim(string(payload.Total), `"`), strings.Trim(string(payload.Speed), `"`))
		}
		if err := s.service.WireMigrationProgress(c.Request.Context(), input.CallbackParam, message); err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "ok", "time": s.config.Now().Unix()})
		return
	}
	code, validCode := parseCallbackCode(payload.Code)
	if !validCode {
		apiFailure(c, http.StatusBadRequest, "INVALID_RECEIPT_RESULT", "回执缺少有效结果码")
		return
	}
	if err := s.service.WireCallbackMessage(c.Request.Context(), input.CallbackParam, action, code == 200, payload.Msg); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "ok", "time": s.config.Now().Unix()})
}

type legacyCallback struct {
	State         json.RawMessage
	Action        string
	CallbackParam string
	Timestamp     string
	Sign          string
	Data          json.RawMessage
}

func readLegacyCallback(request *http.Request) (legacyCallback, error) {
	if strings.Contains(strings.ToLower(request.Header.Get("Content-Type")), "application/json") {
		var input struct {
			State         json.RawMessage `json:"state"`
			Action        string          `json:"action"`
			CallbackParam string          `json:"callback_param"`
			Timestamp     string          `json:"timestamp"`
			Sign          string          `json:"sign"`
			Data          json.RawMessage `json:"data"`
		}
		if err := json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(&input); err != nil {
			return legacyCallback{}, err
		}
		data := input.Data
		var encoded string
		if json.Unmarshal(data, &encoded) == nil {
			data = json.RawMessage(encoded)
		}
		return legacyCallback{State: input.State, Action: input.Action, CallbackParam: input.CallbackParam, Timestamp: input.Timestamp, Sign: input.Sign, Data: data}, nil
	}
	if err := request.ParseForm(); err != nil {
		return legacyCallback{}, err
	}
	data := request.PostForm.Get("data")
	if data == "" {
		data = request.Form.Get("data")
	}
	state, _ := json.Marshal(request.Form.Get("state"))
	return legacyCallback{
		State:         state,
		Action:        request.Form.Get("action"),
		CallbackParam: request.Form.Get("callback_param"),
		Timestamp:     request.Form.Get("timestamp"),
		Sign:          request.Form.Get("sign"),
		Data:          json.RawMessage(data),
	}, nil
}

func callbackCode(raw json.RawMessage) int64 {
	value, _ := parseCallbackCode(raw)
	return value
}

func parseCallbackCode(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		value, err := number.Int64()
		return value, err == nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		value, err := strconv.ParseInt(text, 10, 64)
		return value, err == nil
	}
	return 0, false
}

func absDuration(value time.Duration) time.Duration {
	if value < 0 {
		return -value
	}
	return value
}

func bindJSON(c *gin.Context, target any) bool {
	if err := c.ShouldBindJSON(target); err != nil {
		bindingFailure(c, target, err)
		return false
	}
	return true
}

func getPrincipal(c *gin.Context) master.Principal {
	value, ok := c.Get(string(principalKey))
	if !ok {
		return master.Principal{}
	}
	principal, _ := value.(master.Principal)
	return principal
}
