package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

type panelSession struct {
	host     int64
	token    string
	assetKey string
	pveKey   string
	origin   string
	expires  time.Time
}
type panelSessions struct {
	mu      sync.Mutex
	entries map[string]panelSession
	reads   map[string]panelCacheEntry
	epoch   uint64
	flight  singleflight.Group
}

func (s *Server) createPanelSession(c *gin.Context) {
	id, ok := hostParam(c, "host")
	if !ok {
		return
	}
	if !s.config.HostHub.Online(id) {
		apiFailure(c, http.StatusServiceUnavailable, "HOST_OFFLINE", "宿主机当前离线")
		return
	}
	origin := c.GetHeader("Origin")
	if origin == "" {
		scheme := "http"
		if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		origin = scheme + "://" + c.Request.Host
	}
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host != c.Request.Host || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		apiFailure(c, 400, "INVALID_ORIGIN", "无效的请求来源")
		return
	}
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		writeError(c, err)
		return
	}
	key := hex.EncodeToString(random)
	if _, err = rand.Read(random); err != nil {
		writeError(c, err)
		return
	}
	assetKey := hex.EncodeToString(random)
	// Never expose the general plugin asset key to the PVE document, or
	// make its API reachable with an unrelated plugin's asset key.
	if _, err = rand.Read(random); err != nil {
		writeError(c, err)
		return
	}
	pveKey := hex.EncodeToString(random)
	path := fmt.Sprintf("/host-console/%d/", id)
	session := panelSession{host: id, token: strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")), assetKey: assetKey, pveKey: pveKey, origin: origin, expires: time.Now().Add(12 * time.Hour)}
	s.panels.mu.Lock()
	now := time.Now()
	for k, v := range s.panels.entries {
		if now.After(v.expires) {
			delete(s.panels.entries, k)
		}
	}
	s.panels.entries[key] = session
	s.panels.mu.Unlock()
	http.SetCookie(c.Writer, &http.Cookie{Name: fmt.Sprintf("openqz_panel_%d", id), Value: key, Path: path, HttpOnly: true, Secure: parsed.Scheme == "https", SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"url": path})
}

type panelRequest struct {
	AcceptGzip   bool   `json:"acceptGzip,omitempty"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Query        string `json:"query,omitempty"`
	Origin       string `json:"origin"`
	Prefix       string `json:"prefix"`
	ContentType  string `json:"contentType,omitempty"`
	PVETicket    string `json:"pveTicket,omitempty"`
	PVECSRF      string `json:"pveCSRF,omitempty"`
	Body         []byte `json:"body,omitempty"`
	Offset       int    `json:"offset,omitempty"`
	UploadID     string `json:"uploadId,omitempty"`
	UploadOffset int    `json:"uploadOffset,omitempty"`
	UploadMore   bool   `json:"uploadMore,omitempty"`
}
type panelResponse struct {
	Gzip   bool        `json:"gzip,omitempty"`
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
	More   bool        `json:"more"`
}

func (s *Server) proxyPanel(c *gin.Context) {
	id, ok := hostParam(c, "host")
	if !ok {
		return
	}
	cookie, _ := c.Cookie(fmt.Sprintf("openqz_panel_%d", id))
	requestPath := c.Param("path")
	assetKey := ""
	pveUI := false
	if strings.HasPrefix(requestPath, "/assets/") {
		key, rest, _ := strings.Cut(strings.TrimPrefix(requestPath, "/assets/"), "/")
		pveUI = strings.HasPrefix(rest, "integrations/pve/")
		if pveUI || (c.Request.Method == http.MethodGet && strings.HasPrefix(rest, "plugin-ui/")) || strings.HasPrefix(rest, "integrations/ikuai/") {
			assetKey = key
			requestPath = "/" + rest
		} else if len(key) == 64 {
			if _, err := hex.DecodeString(key); err == nil {
				c.Status(404)
				return
			}
		}
	}
	if strings.HasPrefix(requestPath, "/integrations/pve/") && (!pveUI || assetKey == "") {
		c.Status(http.StatusNotFound)
		return
	}
	s.panels.mu.Lock()
	session, found := s.panels.entries[cookie]
	if assetKey != "" {
		found = false
		for _, candidate := range s.panels.entries {
			expected := candidate.assetKey
			if pveUI {
				expected = candidate.pveKey
			}
			if candidate.host == id && expected == assetKey && time.Now().Before(candidate.expires) {
				session, found = candidate, true
				break
			}
		}
	}
	if found && time.Now().After(session.expires) {
		delete(s.panels.entries, cookie)
		found = false
	}
	s.panels.mu.Unlock()
	if !found || session.host != id {
		apiFailure(c, 401, "SESSION_EXPIRED", "面板会话已失效，请重新打开")
		return
	}
	principal, err := s.service.Session(c.Request.Context(), session.token)
	if err != nil || principal.Kind != "admin" {
		apiFailure(c, 401, "SESSION_EXPIRED", "管理员登录已失效，请重新登录")
		return
	}
	permissions, err := s.service.EffectivePermissions(c.Request.Context(), principal.ID)
	if err != nil || !permissions["nodes.write"] {
		apiFailure(c, 403, "FORBIDDEN", "当前账号没有宿主机管理权限")
		return
	}
	if requestPath == "/asset-key" && c.Request.Method == http.MethodGet && assetKey == "" {
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"key": session.assetKey, "pveKey": session.pveKey})
		return
	}
	routerUI := assetKey != "" && strings.HasPrefix(requestPath, "/integrations/ikuai/")
	if routerUI || pveUI {
		c.Header("Access-Control-Allow-Origin", "null")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		allowed := "Content-Type, X-Requested-With"
		if pveUI {
			allowed += ", X-OpenQZ-PVE-Ticket, CSRFPreventionToken"
			c.Header("Referrer-Policy", "no-referrer")
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Cache-Control", "no-store")
		}
		c.Header("Access-Control-Allow-Headers", allowed)
		if c.Request.Method == http.MethodOptions {
			c.Status(204)
			return
		}
	}
	if c.Request.Method != http.MethodGet && c.GetHeader("Origin") != session.origin && !((routerUI || pveUI) && c.GetHeader("Origin") == "null") {
		apiFailure(c, 403, "INVALID_ORIGIN", "请求来源不匹配")
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20+1))
	if err != nil || len(body) > 2<<20 {
		apiFailure(c, 413, "BODY_TOO_LARGE", "面板请求超过 2 MiB")
		return
	}
	prefix := "/host-console/" + strconv.FormatInt(id, 10)
	if assetKey != "" {
		prefix += "/assets/" + assetKey
	}
	req := panelRequest{Method: c.Request.Method, Path: requestPath, Query: c.Request.URL.RawQuery, Origin: session.origin, Prefix: prefix, ContentType: c.GetHeader("Content-Type"), Body: body}
	if pveUI {
		req.PVETicket = c.GetHeader("X-OpenQZ-PVE-Ticket")
		req.PVECSRF = c.GetHeader("CSRFPreventionToken")
		if len(req.PVETicket) > 8192 || len(req.PVECSRF) > 1024 {
			c.Status(http.StatusRequestHeaderFieldsTooLarge)
			return
		}
	}
	if req.Path == "" {
		req.Path = "/"
	}
	ttl := panelReadTTL(req)
	if ttl == 0 && req.Method != http.MethodGet {
		s.panels.clearReads()
		defer s.panels.clearReads()
	}
	result, err := s.cachedPanelRequest(c.Request.Context(), id, req, ttl)
	if err != nil {
		hostReply(c, 0, nil, err)
		return
	}
	content := result.Body
	for _, key := range []string{"Content-Type", "Content-Security-Policy", "Cache-Control", "ETag", "Access-Control-Allow-Origin"} {
		if v := result.Header.Get(key); v != "" {
			c.Header(key, v)
		}
	}
	c.Data(result.Status, result.Header.Get("Content-Type"), content)
}

func (s *Server) fetchPanel(ctx context.Context, id int64, req panelRequest) (panelResponse, error) {
	req.AcceptGzip = req.Method == http.MethodGet
	body := req.Body
	if len(body) > 96<<10 {
		random := make([]byte, 16)
		if _, err := rand.Read(random); err != nil {
			return panelResponse{}, err
		}
		req.UploadID = hex.EncodeToString(random)
		for offset := 0; offset < len(body); {
			end := min(offset+(96<<10), len(body))
			req.Body, req.UploadOffset, req.UploadMore = body[offset:end], offset, end < len(body)
			if !req.UploadMore {
				break
			}
			raw, _ := json.Marshal(req)
			ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			outcome, err := s.config.HostHub.PanelRequest(ctx, id, raw)
			cancel()
			if err != nil {
				return panelResponse{}, err
			}
			if outcome.State != "succeeded" {
				return panelResponse{}, fmt.Errorf("%s", outcome.Error)
			}
			offset = end
		}
	}
	var result panelResponse
	var content []byte
	for {
		raw, _ := json.Marshal(req)
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		outcome, err := s.config.HostHub.PanelRequest(ctx, id, raw)
		cancel()
		if err != nil {
			return panelResponse{}, err
		}
		if outcome.State != "succeeded" {
			return panelResponse{}, fmt.Errorf("%s", outcome.Error)
		}
		previous := result.Gzip
		result = panelResponse{}
		if err := json.Unmarshal(outcome.Result, &result); err != nil {
			return panelResponse{}, err
		}
		if req.Offset > 0 && previous != result.Gzip {
			return panelResponse{}, fmt.Errorf("面板资源编码已变化，请刷新重试")
		}
		content = append(content, result.Body...)
		if len(content) > 16<<20 {
			return panelResponse{}, fmt.Errorf("面板响应超过 16 MiB")
		}
		if !result.More {
			break
		}
		req.Offset += len(result.Body)
		if len(result.Body) == 0 {
			return panelResponse{}, fmt.Errorf("面板响应不完整")
		}
	}

	if result.Gzip {
		zr, err := gzip.NewReader(bytes.NewReader(content))
		if err != nil {
			return panelResponse{}, err
		}
		defer zr.Close()
		content, err = io.ReadAll(io.LimitReader(zr, 16<<20+1))
		if err != nil {
			return panelResponse{}, err
		}
		if len(content) > 16<<20 {
			return panelResponse{}, fmt.Errorf("面板响应超过 16 MiB")
		}
		result.Gzip = false
	}
	result.Body = content
	return result, nil
}
