package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type adminConsoleNode struct {
	actions     []string
	passwordErr error
}

func (n *adminConsoleNode) Execute(_ context.Context, _ master.Node, _ master.Instance, operation master.Operation) (master.NodeResult, error) {
	if operation.Action == "state" {
		return master.NodeResult{State: "running"}, nil
	}
	return master.NodeResult{Pending: true}, nil
}
func (n *adminConsoleNode) PortalOperation(_ context.Context, node master.Node, instance master.Instance, action string, _ map[string]any) (map[string]any, error) {
	n.actions = append(n.actions, action)
	switch action {
	case "thumbnail":
		return map[string]any{"pic": "base64-image"}, nil
	case "vnc":
		if node.Type == "hyperv" {
			return map[string]any{"type": "hyperv", "url": "https://console.invalid/"}, nil
		}
		return map[string]any{"type": "kvm", "host": "localhost", "token": instance.Name, "password": "dummy-vnc-secret"}, nil
	case "iso-list":
		return map[string]any{"items": []string{"installer.iso"}}, nil
	case "history-cpu":
		return map[string]any{"items": []map[string]any{{"optime": 1796558400, "vm_value": 42}}}, nil
	case "password":
		if n.passwordErr != nil {
			return nil, n.passwordErr
		}
		return map[string]any{"nodePrivateResult": "dummy-password"}, nil
	default:
		return map[string]any{"ok": true}, nil
	}
}

func TestAdminEmbeddedInstanceWorkspace(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/embed.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nodeClient := &adminConsoleNode{}
	service := master.New(db, nodeClient)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	if err := service.Bootstrap(ctx, "root", "root-example-password"); err != nil {
		t.Fatal(err)
	}
	writer := master.Admin{Username: "writer", DisplayName: "Writer", Permissions: []string{"instances.read", "instances.write"}}
	if _, err := service.SaveAdmin(ctx, "root", writer, "writer-example-password", true); err != nil {
		t.Fatal(err)
	}
	reader := master.Admin{Username: "reader", DisplayName: "Reader", Permissions: []string{"instances.read"}}
	if _, err := service.SaveAdmin(ctx, "root", reader, "reader-example-password", true); err != nil {
		t.Fatal(err)
	}
	login := func(name, password string) string {
		t.Helper()
		token, err := service.LoginAdmin(ctx, name, password)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	readerToken := login("reader", "reader-example-password")
	writerToken := login("writer", "writer-example-password")
	otherWriterSession := login("writer", "writer-example-password")
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "local-key"})
	if err != nil {
		t.Fatal(err)
	}
	hyperv, err := service.AddNode(ctx, master.Node{Name: "hyper-v", Type: "hyperv", URL: "http://localhost:8001", APIKey: "local-key"})
	if err != nil {
		t.Fatal(err)
	}
	create := func(name, ip, nodeID string) string {
		t.Helper()
		task, err := service.Create(ctx, master.Instance{Name: name, NodeID: nodeID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10, SnapshotLimit: 1, Network: map[string]any{"eth1": map[string]any{"ip": ip, "dns1": "192.0.2.53", "secret": "private-config"}}}, "initial-password", "panel-example-password")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "create", true); err != nil {
			t.Fatal(err)
		}
		return task.InstanceID
	}
	first := create("workspace-vm", "192.0.2.15", node.ID)
	second := create("other-vm", "192.0.2.16", hyperv.ID)
	portalToken, err := service.LoginPortal(ctx, "instance", "workspace-vm", "panel-example-password")
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	vmPath := "/admin/instances/" + first
	otherPath := "/admin/instances/" + second
	issue := func(path, token string) (string, time.Time) {
		t.Helper()
		w := request("POST", path+"/embed-session", token, "", 201)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("workspace token may be cached")
		}
		var result struct {
			Token     string
			ExpiresAt time.Time
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Token) != 64 {
			t.Fatalf("invalid session response %v", err)
		}
		return result.Token, result.ExpiresAt
	}
	request("POST", vmPath+"/embed-session", portalToken, "", 403)
	request("POST", "/admin/instances/missing/embed-session", writerToken, "", 404)
	readerEmbed, expires := issue(vmPath, readerToken)
	if !expires.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("expiry = %v", expires)
	}
	writerEmbed, _ := issue(vmPath, writerToken)
	otherEmbed, _ := issue(vmPath, otherWriterSession)
	for _, auth := range []string{readerToken, readerEmbed} {
		detail := request("GET", vmPath, auth, "", 200)
		var instance struct {
			VirtualType string
			Network     map[string]map[string]string
		}
		if err := json.Unmarshal(detail.Body.Bytes(), &instance); err != nil {
			t.Fatal(err)
		}
		if instance.VirtualType != "kvm" || instance.Network["eth1"]["ip"] != "192.0.2.15" || strings.Contains(detail.Body.String(), "private-config") || strings.Contains(detail.Body.String(), "panelHash") {
			t.Fatalf("unsafe/incomplete instance view: %s", detail.Body)
		}
		request("GET", vmPath+"/images", auth, "", 200)
		request("GET", vmPath+"/monitor", auth, "", 200)
		if w := request("GET", vmPath+"/thumbnail", auth, "", 200); w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), `"pic":"base64-image"`) {
			t.Fatal("thumbnail response mismatch")
		}
		if w := request("GET", vmPath+"/history/cpu", auth, "", 200); !strings.Contains(w.Body.String(), `"supported":false`) {
			t.Fatalf("KVM history capability mismatch: %s", w.Body)
		}
		request("GET", vmPath+"/isos", auth, "", 200)
		request("GET", vmPath+"/network/rules", auth, "", 200)
		request("GET", vmPath+"/network/ports/available", auth, "", 200)
		request("GET", vmPath+"/tasks", auth, "", 200)
		request("GET", vmPath+"/recovery-points/snapshot", auth, "", 200)
		request("GET", vmPath+"/vnc", auth, "", 403)
		request("GET", vmPath+"/credentials", auth, "", 403)
		request("POST", vmPath+"/panel-password", auth, `{"password":"new-panel-password"}`, 403)
		request("POST", vmPath+"/boot-order", auth, `{"boot":"CD"}`, 403)
	}
	for _, path := range []string{"/admin/me", "/admin/instances", otherPath, otherPath + "/vnc", "/admin/nodes"} {
		request("GET", path, writerEmbed, "", 403)
	}
	request("GET", "/portal/instances/"+first+"/monitor", writerEmbed, "", 403)
	request("PUT", vmPath+"/config", writerEmbed, `{}`, 403)
	request("DELETE", vmPath, writerEmbed, "", 403)
	request("POST", vmPath+"/embed-session", writerEmbed, "", 403)
	request("GET", otherPath+"/credentials", writerEmbed, "", 403)
	request("POST", vmPath+"/panel-password", writerToken, `{"password":"new-panel-password"}`, 200)
	request("POST", vmPath+"/actions", writerEmbed, `{"action":"lock"}`, 403)
	request("POST", vmPath+"/actions", writerEmbed, `{"action":"reinstall","os":"unlisted","osType":"ubuntu","osPassword":"system-example-password"}`, 403)
	if w := request("GET", vmPath+"/vnc", writerEmbed, "", 200); w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(w.Body.String(), `"type":"kvm"`) {
		t.Fatalf("VNC response mismatch: %s", w.Body)
	}
	request("POST", vmPath+"/iso", writerEmbed, `{"iso":"installer.iso"}`, 200)
	request("POST", vmPath+"/boot-order", writerEmbed, `{"boot":"CD"}`, 200)
	request("POST", vmPath+"/sync-time", writerEmbed, `{"enabled":false}`, 400)
	if w := request("POST", vmPath+"/system-password", writerEmbed, `{"password":"changed-example-password"}`, 200); !strings.Contains(w.Body.String(), `"ok":true`) || strings.Contains(w.Body.String(), "dummy-password") {
		t.Fatalf("system-password response must only acknowledge the update: %s", w.Body)
	}
	if w := request("GET", vmPath+"/credentials", writerEmbed, "", 200); w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(w.Body.String(), `"panelPassword":"new-panel-password"`) || !strings.Contains(w.Body.String(), `"systemPassword":"changed-example-password"`) {
		t.Fatal("scoped credentials did not reflect the password update")
	}
	hypervEmbed, _ := issue(otherPath, writerToken)
	request("GET", otherPath+"/history/cpu", hypervEmbed, "", 200)
	request("POST", otherPath+"/sync-time", hypervEmbed, `{"enabled":false}`, 200)
	if w := request("GET", otherPath+"/vnc", hypervEmbed, "", 200); !strings.Contains(w.Body.String(), `"type":"hyperv"`) || !strings.Contains(w.Body.String(), `"url":"https://console.invalid/"`) {
		t.Fatalf("Hyper-V VNC response mismatch: %s", w.Body)
	}
	if w := request("GET", vmPath, writerEmbed, "", 200); !strings.Contains(w.Body.String(), `"mountedISO":"installer.iso"`) || !strings.Contains(w.Body.String(), `"bootMode":"CD"`) {
		t.Fatalf("console settings not persisted: %s", w.Body)
	}
	request("POST", vmPath+"/recovery-points/snapshot", writerEmbed, "", 202)
	writer.Permissions = []string{"instances.read"}
	if _, err := service.SaveAdmin(ctx, "root", writer, "", false); err != nil {
		t.Fatal(err)
	}
	request("GET", vmPath+"/vnc", writerEmbed, "", 403)
	request("GET", vmPath+"/monitor", writerEmbed, "", 200)
	request("POST", "/admin/logout", writerToken, "", 204)
	request("GET", vmPath+"/monitor", writerEmbed, "", 401)
	request("GET", vmPath+"/monitor", otherEmbed, "", 200)
	now = now.Add(5 * time.Minute)
	request("GET", vmPath+"/monitor", readerEmbed, "", 401)
	request("GET", vmPath+"/monitor", readerToken, "", 200)
}

func TestUncertainPortalPasswordChangeKeepsBusyWithoutStoringPassword(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/portal-password.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nodeClient := &adminConsoleNode{passwordErr: networkTimeout{}}
	service := master.New(db, nodeClient)
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "hyperv", URL: "http://localhost", APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Create(ctx, master.Instance{Name: "vm", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10}, "initial-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	who := master.Principal{Kind: "admin"}
	input := map[string]any{"password": "changed-password"}
	if _, err := service.PortalOperation(ctx, who, job.InstanceID, "password", input); !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), "请求超时") || strings.Contains(err.Error(), "fixture-private-response") {
		t.Fatalf("uncertain operation error: %v", err)
	}
	saved, err := db.Instance(ctx, job.InstanceID)
	if err != nil || saved.BusyTask == "" || saved.State != "running" {
		t.Fatalf("uncertain operation released reservation: %+v %v", saved, err)
	}
	job, err = db.Task(ctx, saved.BusyTask)
	if err != nil || job.State != "unknown" || !strings.Contains(job.Message, "请求超时") {
		t.Fatalf("uncertain operation task: %+v %v", job, err)
	}
	credentials, err := service.InstanceCredentials(ctx, who, saved.ID)
	if err != nil || credentials.SystemPassword != "initial-password" {
		t.Fatal("uncertain operation persisted an unconfirmed password")
	}
	if _, err := service.PortalOperation(ctx, who, saved.ID, "password", input); !errors.Is(err, master.ErrConflict) || len(nodeClient.actions) != 1 {
		t.Fatalf("uncertain operation allowed a second dispatch: %v", err)
	}
}
