package httpapi

import (
	"encoding/json"
	"testing"
)

func TestPanelCacheRetainsReadsAndExcludesOperations(t *testing.T) {
	req := panelRequest{Method: "POST", Path: "/api/v1/plugins/com.openqz.hyperv.storage/web-call", Prefix: "/host-console/1"}
	for _, call := range []struct {
		function, operation string
		cached              bool
	}{
		{"settings", "", true},
		{"pageQuery", "listStoragePools", true},
		{"pageQuery", "listStoragePools", false},
		{"pageQuery", "ping", false},
		{"startOperation", "deleteMapping", false},
		{"saveSettings", "", false},
		{"operationStatus", "", false},
	} {
		input := map[string]any{"operation": call.operation}
		if call.function == "pageQuery" && call.operation == "listStoragePools" && !call.cached {
			input["params"] = map[string]any{"refresh": true}
		}
		req.Body, _ = json.Marshal(map[string]any{"function": call.function, "input": input})
		if cached := panelReadTTL(req) > 0; cached != call.cached {
			t.Fatalf("%s/%s cache=%v", call.function, call.operation, cached)
		}
	}
	first := panelCacheKey(req)
	req.Prefix = "/host-console/2"
	if first == panelCacheKey(req) {
		t.Fatal("different host scopes shared a cache key")
	}
	req.Prefix = "/host-console/1/assets/other-session"
	if first == panelCacheKey(req) {
		t.Fatal("different session asset paths shared a cache key")
	}
}
