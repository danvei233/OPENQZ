package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type deploymentMode struct {
	readOnly, disableExpiry, blockDelete, armExpiryOnSave bool
}

func readDeploymentMode() (deploymentMode, error) {
	mode := deploymentMode{}
	for _, flag := range []struct {
		name  string
		value *bool
	}{
		{"OPENQZ_STAGING_READ_ONLY", &mode.readOnly},
		{"OPENQZ_DISABLE_EXPIRY_SCHEDULER", &mode.disableExpiry},
		{"OPENQZ_EXPIRY_ARM_ON_SAVE", &mode.armExpiryOnSave},
		{"OPENQZ_BLOCK_INSTANCE_DELETE", &mode.blockDelete},
	} {
		if value := strings.TrimSpace(os.Getenv(flag.name)); value != "" {
			enabled, err := strconv.ParseBool(value)
			if err != nil {
				return deploymentMode{}, fmt.Errorf("%s must be a boolean", flag.name)
			}
			*flag.value = enabled
		}
	}
	return mode, nil
}

func (m deploymentMode) expiryEnabled() bool {
	return !m.readOnly && !m.disableExpiry
}

func (m deploymentMode) guard(api http.Handler) http.Handler {
	if !m.readOnly && !m.blockDelete {
		return api
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validRequestPath(r) {
			http.NotFound(w, r)
			return
		}
		p := r.URL.Path
		// Gin redirects a trailing slash to the registered route. Apply protective
		// blocks to both forms while allowing only exact staging session routes.
		parts := strings.Split(strings.TrimSuffix(p, "/"), "/")
		adminInstance := len(parts) >= 6 && strings.Join(parts[:5], "/") == "/api/v1/admin/instances"
		portalInstance := len(parts) >= 6 && strings.Join(parts[:5], "/") == "/api/v1/portal/instances"
		if m.readOnly {
			read := r.Method == http.MethodGet || r.Method == http.MethodHead
			// VNC is interactive guest access, despite using GET.
			vnc := (adminInstance || portalInstance) && len(parts) == 7 && parts[6] == "vnc"
			if (!read || vnc) && !stagingSessionRequest(r, adminInstance && len(parts) == 7 && parts[6] == "embed-session") {
				writeDeploymentError(w, `{"error":"预览环境仅供查看，已禁用操作"}`)
				return
			}
		}
		route := strings.TrimSuffix(p, "/")
		if m.blockDelete && r.Method == http.MethodPost && (route == "/index.php/api/cloud/delete" || route == "/api/cloud/delete") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":0,"msg":"当前部署已禁用删除云主机"}`))
			return
		}
		if m.blockDelete && r.Method == http.MethodDelete && adminInstance && len(parts) == 6 {
			writeDeploymentError(w, `{"error":"当前部署已禁用删除云主机"}`)
			return
		}
		api.ServeHTTP(w, r)
	})
}

func stagingSessionRequest(r *http.Request, embed bool) bool {
	p := r.URL.Path
	if r.Method != http.MethodPost || strings.HasSuffix(p, "/") || r.URL.EscapedPath() != p {
		return false
	}
	switch p {
	case "/api/v1/admin/login", "/api/v1/admin/logout", "/api/v1/portal/login", "/api/v1/portal/logout":
		return true
	default:
		return embed
	}
}

func writeDeploymentError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(message))
}
