package httpapi

import (
	"net/http"
	"testing"
)

func TestControllerUpgradeReloadsPanelEntry(t *testing.T) {
	for _, path := range []string{"/", "/index.html", "/api/v1/system-update"} {
		if ttl := panelReadTTL(panelRequest{Method: http.MethodGet, Path: path}); ttl != 0 {
			t.Errorf("controller upgrade would keep stale %s for %s", path, ttl)
		}
	}
}
