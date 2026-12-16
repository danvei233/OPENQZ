package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestAdminRecycleRestoresOnlyAuthorizedAssignments(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/recycle.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(context.Background(), "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{})
	request := func(method, path, token, body string, status int, output any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		if output != nil {
			if err := json.Unmarshal(w.Body.Bytes(), output); err != nil {
				t.Fatal(err)
			}
		}
		if strings.Contains(w.Body.String(), "passwordHash") || strings.Contains(w.Body.String(), "$2a$") {
			t.Fatal("password hash exposed")
		}
	}
	login := func(username, password string, status int) string {
		t.Helper()
		var out struct{ Token string }
		request(http.MethodPost, "/login", "", `{"username":"`+username+`","password":"`+password+`"}`, status, &out)
		return out.Token
	}
	root := login("root", "sample-root-password", 200)
	const operatorBody = `{"username":"operator","displayName":"Operator","password":"sample-operator","permissions":["admins.read","admins.write","roles.read","roles.write","nodes.read"]}`
	request("POST", "/admins", root, operatorBody, 201, nil)
	operator := login("operator", "sample-operator", 200)
	var role wireRole
	const roleBody = `{"name":"Infrastructure","permissions":["nodes.write"]}`
	request("POST", "/roles", root, roleBody, 201, &role)
	rolePath := "/roles/" + role.ID.String()
	var targetAdmin wireAdmin
	targetBody := `{"username":"target","displayName":"Target","password":"sample-target","roleIds":[` + role.ID.String() + `],"permissions":["nodes.read"]}`
	request("POST", "/admins", root, targetBody, 201, &targetAdmin)
	targetPath := "/admins/" + targetAdmin.ID.String()
	target := login("target", "sample-target", 200)
	request("GET", "/admins/recycle", target, "", 403, nil)
	request("GET", "/roles/recycle", target, "", 403, nil)
	request("DELETE", rolePath, root, "", 409, nil)
	request("DELETE", targetPath, root, "", 204, nil)
	request("GET", "/me", target, "", 401, nil)
	login("target", "sample-target", 401)
	request("POST", "/admins", root, targetBody, 409, nil)
	request("PUT", targetPath, root, targetBody, 404, nil)
	var activeAdmins []wireAdmin
	request("GET", "/admins", operator, "", 200, &activeAdmins)
	for _, admin := range activeAdmins {
		if admin.Username == "target" {
			t.Fatal("archived admin returned in active list")
		}
	}
	var archivedAdmins []wireAdmin
	request("GET", "/admins/recycle", operator, "", 200, &archivedAdmins)
	if len(archivedAdmins) != 1 || archivedAdmins[0].Username != "target" || archivedAdmins[0].ArchivedAt == nil || len(archivedAdmins[0].RoleIDs) != 1 {
		t.Fatalf("archived admins: %+v", archivedAdmins)
	}
	request("POST", targetPath+"/restore", operator, "", 403, nil)
	request("DELETE", rolePath, root, "", 204, nil)
	request("POST", "/roles", root, roleBody, 409, nil)
	request("PUT", rolePath, root, roleBody, 404, nil)
	var activeRoles []wireRole
	request("GET", "/roles", operator, "", 200, &activeRoles)
	if len(activeRoles) != 0 {
		t.Fatalf("archived roles visible: %+v", activeRoles)
	}
	var archivedRoles []wireRole
	request("GET", "/roles/recycle", operator, "", 200, &archivedRoles)
	if len(archivedRoles) != 1 || archivedRoles[0].ID != role.ID || archivedRoles[0].ArchivedAt == nil {
		t.Fatalf("archived roles: %+v", archivedRoles)
	}
	request("POST", targetPath+"/restore", root, "", 409, nil)
	request("POST", rolePath+"/restore", operator, "", 403, nil)
	request("DELETE", rolePath+"/purge", root, "", 409, nil)
	request("POST", rolePath+"/restore", root, "", 204, nil)
	request("POST", targetPath+"/restore", root, "", 204, nil)
	request("GET", "/me", target, "", 401, nil)
	target = login("target", "sample-target", 200)
	request("POST", "/nodes", target, `{"name":"local","type":"kvm","url":"http://localhost","apiKey":"sample-key"}`, 201, nil)
	request("DELETE", targetPath+"/purge", root, "", 404, nil)
	request("DELETE", targetPath, root, "", 204, nil)
	request("DELETE", rolePath, root, "", 204, nil)
	request("DELETE", targetPath+"/purge", root, "", 204, nil)
	request("DELETE", rolePath+"/purge", root, "", 204, nil)
	request("POST", targetPath+"/restore", root, "", 404, nil)
	request("POST", rolePath+"/restore", root, "", 404, nil)
	request("POST", "/roles", root, roleBody, 201, nil)
	request("POST", "/admins", root, `{"username":"target","displayName":"Reused","password":"sample-target"}`, 201, nil)
	request("GET", "/me", target, "", 401, nil)
}

func TestAdminRecycleSuperProtection(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/super.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "root", master.Admin{Username: "root2", DisplayName: "Root 2", Super: true}, "sample-super-password", true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "root", master.Admin{Username: "operator", DisplayName: "Operator", Permissions: []string{"admins.read", "admins.write"}}, "sample-operator", true); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		path, method, actor, password string
		status                        int
	}{
		{"root", "DELETE", "root", "sample-root-password", 409},
		{"root2", "DELETE", "operator", "sample-operator", 403},
		{"root2", "DELETE", "root", "sample-root-password", 204},
		{"root2/restore", "POST", "operator", "sample-operator", 403},
		{"root2/purge", "DELETE", "operator", "sample-operator", 403},
		{"root2/restore", "POST", "root", "sample-root-password", 204},
	} {
		token, err := service.LoginAdmin(ctx, step.actor, step.password)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(step.method, "/api/v1/admin/admins/"+step.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		httpapi.New(service, httpapi.Config{}).ServeHTTP(w, req)
		if w.Code != step.status {
			t.Fatalf("%s %s as %s got %d, want %d: %s", step.method, step.path, step.actor, w.Code, step.status, w.Body)
		}
	}
}

func TestBootstrapLeavesPurgedAdminDeleted(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/bootstrap.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(ctx, "seed", "temporary-bootstrap-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveAdmin(ctx, "seed", master.Admin{Username: "owner", DisplayName: "Owner", Super: true}, "replacement-owner-password", true); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteAdmin(ctx, "owner", "seed"); err != nil {
		t.Fatal(err)
	}
	if err := service.PurgeAdmin(ctx, "owner", "seed"); err != nil {
		t.Fatal(err)
	}
	if err := service.Bootstrap(ctx, "seed", "temporary-bootstrap-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.LoginAdmin(ctx, "seed", "temporary-bootstrap-password"); !errors.Is(err, master.ErrUnauthorized) {
		t.Fatalf("bootstrap account returned after purge: %v", err)
	}
}
