package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/domain"
	"openqz/internal/master"
)

type reasonRepo struct {
	master.Repository
	vm master.Instance
}

func (r reasonRepo) Instance(context.Context, string) (master.Instance, error) { return r.vm, nil }
func (r reasonRepo) Node(context.Context, string) (master.Node, error) {
	return master.Node{Type: "hyperv"}, nil
}
func (r reasonRepo) Task(context.Context, string) (master.Task, error) {
	return master.Task{ID: "832", Action: "restart", State: "pending"}, nil
}

type reasonClient struct{ master.NodeClient }

func (reasonClient) PortalOperation(context.Context, master.Node, master.Instance, string, map[string]any) (map[string]any, error) {
	return map[string]any{"result": true}, nil
}
func checkReason(t *testing.T, w *httptest.ResponseRecorder, status int, code string, parts ...string) {
	t.Helper()
	var out map[string]string
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || w.Code != status || out["code"] != code || out["error"] == "" {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	for _, part := range parts {
		if !strings.Contains(out["error"], part) {
			t.Fatalf("missing %s in %s", part, w.Body.String())
		}
	}
}
func TestTerminalConflictReasons(t *testing.T) {
	expiry := time.Date(2026, 11, 8, 16, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		code  string
		vm    master.Instance
		parts []string
	}{
		{"INSTANCE_EXPIRED", master.Instance{State: "running", ControllerHostID: 1, ControllerInstanceID: 2, ExpiresAt: &expiry}, []string{"终端", "2026-11-09 00:00:00", "续期"}},
		{"INSTANCE_NOT_RUNNING", master.Instance{State: "stopped", ControllerHostID: 1, ControllerInstanceID: 2}, []string{"关机", "开机"}},
		{"CONTROLLER_NOT_BOUND", master.Instance{State: "running"}, []string{"绑定", "控制器"}},
		{"CONTROLLER_BINDING_INVALID", master.Instance{State: "running", Configuration: map[string]any{"controllerHostId": "bad"}}, []string{"绑定", "管理员"}},
	} {
		t.Run(tt.code, func(t *testing.T) {
			tt.vm.ID = "42"
			svc := master.New(reasonRepo{vm: tt.vm}, reasonClient{})
			svc.Now = func() time.Time { return expiry.Add(time.Hour) }
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"op":"open"}`))
			c.Params = gin.Params{{Key: "id", Value: "42"}}
			c.Set(string(principalKey), master.Principal{Kind: "instance", ID: "42"})
			(&Server{service: svc}).portalGuestTerminal(c)
			checkReason(t, w, 409, tt.code, tt.parts...)
			if tt.vm.ExpiresAt != nil {
				if _, err := svc.PortalOperation(context.Background(), master.Principal{Kind: "admin"}, "42", "guest-terminal", map[string]any{}); err != nil {
					t.Error(err)
				}
				_, err := svc.PortalOperation(context.Background(), master.Principal{Kind: "instance", ID: "41"}, "42", "guest-terminal", nil)
				if !errors.Is(err, master.ErrNotFound) {
					t.Error("instance disclosure", err)
				}
			}
		})
	}
}
func TestRemoteFailureReason(t *testing.T) {
	for _, tt := range []struct {
		vm           master.Instance
		code, detail string
	}{
		{master.Instance{State: "running", NetworkDisabled: true}, "NETWORK_DISABLED", "网络"},
		{master.Instance{State: "running", BusyTask: "832"}, "INSTANCE_BUSY", "832"},
		{master.Instance{State: "running", ExpiryStatus: "applied"}, "EXPIRY_POLICY_ACTIVE", "已执行"},
	} {
		tt.vm.ID = "42"
		svc := master.New(reasonRepo{vm: tt.vm}, nil)
		_, e := svc.RemoteTarget(context.Background(), master.Principal{Kind: "instance", ID: "42"}, "42", "desktop")
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeError(c, e)
		checkReason(t, w, 409, tt.code, tt.detail)
	}
}
func TestInvalidRequestDetails(t *testing.T) {
	for _, tt := range []struct{ body, code, part string }{
		{`{"op":"unknown","data":"private-value"}`, "INVALID_FIELD", "open"},
		{`{"rows":8}`, "INVALID_FIELD", "op"},
		{`{"op":"resize","rows":"private-value"}`, "INVALID_FIELD", "rows"},
		{`{"data":"private-value"`, "INVALID_JSON", "JSON"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
		(&Server{}).portalGuestTerminal(c)
		checkReason(t, w, 400, tt.code, tt.part)
		if strings.Contains(w.Body.String(), "private-value") {
			t.Error("input leaked")
		}
	}
}
func TestAPIFailureCodes(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrHostOffline, 503, "HOST_OFFLINE"}, {context.DeadlineExceeded, 504, "HOST_TIMEOUT"}, {domain.ErrGuestOffline, 502, "GUEST_OFFLINE"}, {errors.New("private-value"), 500, "INTERNAL_ERROR"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeError(c, tt.err)
		checkReason(t, w, tt.status, tt.code)
		if strings.Contains(w.Body.String(), "private-value") {
			t.Error("internal error leaked")
		}
	}
}

type wireFailure string

func (e wireFailure) Error() string          { return string(e) }
func (e wireFailure) NodeDiagnostic() string { return string(e) }

func TestControllerResponses(t *testing.T) {
	for _, tt := range []struct {
		raw        string
		status     int
		code, part string
	}{
		{"guest is offline", 502, "GUEST_OFFLINE", "来宾"},
		{"terminal session unavailable", 409, "TERMINAL_SESSION_EXPIRED", "重新连接"},
		{"Too many active requests", 429, "HOST_LIMIT", "稍后"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeError(c, wireFailure(tt.raw))
		checkReason(t, w, tt.status, tt.code, tt.part)
	}
}
func TestPortalFieldErrors(t *testing.T) {
	for _, tt := range []struct {
		url, code, part string
		handle          func(*gin.Context)
	}{
		{"/?limit=x", "INVALID_FIELD", "limit", (&Server{}).availableInstancePorts},
		{"/", "INVALID_FIELD", "metric", (&Server{}).portalMonitorHistory},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", tt.url, nil)
		tt.handle(c)
		checkReason(t, w, 400, tt.code, tt.part)
	}
}
func TestBusinessValidation(t *testing.T) {
	var in struct {
		CPU int `json:"cpu" binding:"min=1,max=256"`
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"cpu":257}`))
	if (&Server{}).bindBusinessJSON(c, &in) {
		t.Fatal("accepted invalid CPU count")
	}
	checkReason(t, w, 400, "INVALID_FIELD", "cpu", "256")
}
