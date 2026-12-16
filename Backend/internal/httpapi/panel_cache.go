package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type panelCacheEntry struct {
	response panelResponse
	until    time.Time
}

// Only explicitly identified reads are retained. Authorization is checked by
// proxyPanel before consulting this cache, including for asset-key requests.
func panelReadTTL(req panelRequest) time.Duration {
	if req.Method == http.MethodGet {
		switch {
		case strings.HasPrefix(req.Path, "/plugin-ui/"),
			strings.HasPrefix(req.Path, "/assets/"),
			strings.HasPrefix(req.Path, "/integrations/ikuai/static/"),
			req.Path == "/ice.svg", req.Path == "/", req.Path == "/index.html":
			return 10 * time.Minute
		case req.Path == "/api/v1/plugins", req.Path == "/api/v1/status":
			return 5 * time.Second
		}
	}
	if req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/web-call") && strings.HasPrefix(req.Path, "/api/v1/plugins/com.openqz.hyperv") {
		var call struct {
			Function string `json:"function"`
			Input    struct {
				Operation string `json:"operation"`
				Params    struct {
					Refresh bool `json:"refresh"`
				} `json:"params"`
			} `json:"input"`
		}
		if json.Unmarshal(req.Body, &call) != nil {
			return 0
		}
		if call.Function == "settings" {
			return 15 * time.Second
		}
		if call.Function == "pageQuery" {
			if call.Input.Params.Refresh {
				return 0
			}
			switch call.Input.Operation {
			case "listInstances", "getHost", "getHostAddresses", "getHostNetwork", "listStoragePools", "discoverStorage", "getForwardingInfo", "listRecords", "listSnapshots", "listBackups", "getGuestStatus", "listWebForwards":
				if call.Input.Operation == "listStoragePools" {
					return 2 * time.Minute
				}
				return 5 * time.Second
			}
		}
	}
	return 0
}

func panelCacheKey(req panelRequest) string {
	data, _ := json.Marshal(req)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (p *panelSessions) clearReads() {
	p.mu.Lock()
	p.epoch++
	p.reads = nil
	p.mu.Unlock()
}

func (s *Server) cachedPanelRequest(ctx context.Context, host int64, req panelRequest, ttl time.Duration) (panelResponse, error) {
	if ttl == 0 {
		return s.fetchPanel(ctx, host, req)
	}
	p := &s.panels
	key := panelCacheKey(req)
	p.mu.Lock()
	epoch := p.epoch
	if entry, ok := p.reads[key]; ok && time.Now().Before(entry.until) {
		p.mu.Unlock()
		return entry.response, nil
	}
	p.mu.Unlock()
	value, err, _ := p.flight.Do(fmt.Sprintf("%d/%s", epoch, key), func() (any, error) {
		response, err := s.fetchPanel(ctx, host, req)
		if err == nil && response.Status == http.StatusOK {
			p.mu.Lock()
			if p.epoch == epoch {
				if len(p.reads) >= 128 {
					p.reads = nil
				}
				if p.reads == nil {
					p.reads = make(map[string]panelCacheEntry)
				}
				if len(response.Body) <= 2<<20 {
					p.reads[key] = panelCacheEntry{response, time.Now().Add(ttl)}
				}
			}
			p.mu.Unlock()
		}
		return response, err
	})
	if err != nil {
		return panelResponse{}, err
	}
	return value.(panelResponse), nil
}
