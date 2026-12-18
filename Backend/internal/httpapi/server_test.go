package httpapi_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type fixture struct{}

type wireTask struct {
	ID, InstanceID json.Number
	Action, State  string
}

type wireAdmin struct {
	ID         json.Number
	Username   string
	ArchivedAt *time.Time
	RoleIDs    []json.Number
}

type wireRole struct {
	ID         json.Number
	ArchivedAt *time.Time
}

func businessID(t *testing.T, value any) string {
	t.Helper()
	number, ok := value.(float64)
	id := strconv.FormatFloat(number, 'f', 0, 64)
	if !ok || !master.ValidBusinessID(id) || number != float64(int64(number)) {
		t.Fatalf("expected a positive integer JSON ID, got %#v", value)
	}
	return id
}

func (fixture) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.Action == "create" || op.Action == "reinstall" {
		return master.NodeResult{Pending: true}, nil
	}
	return master.NodeResult{State: "stopped"}, nil
}

func TestAdminProvisionAndPortalAuthorization(t *testing.T) {
	db, err := store.Open("sqlite", t.TempDir()+"/openqz.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(context.Background(), "admin", "sample-admin"); err != nil {
		t.Fatal(err)
	}
	h := httpapi.New(s, httpapi.Config{})
	req := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	asMap := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	admin := "/api/v1/admin"
	portal := "/api/v1/portal"
	req(http.MethodGet, admin+"/nodes", "", "", 401)
	token := asMap(req("POST", admin+"/login", "", `{"username":"admin","password":"sample-admin"}`, 200))["token"].(string)
	defaultExpiry := asMap(req(http.MethodGet, admin+"/settings/expiry", token, "", 200))
	if defaultExpiry["enabled"] != false || defaultExpiry["action"] != "shutdown" || defaultExpiry["gracePeriodHours"] != float64(72) {
		t.Fatalf("unexpected default expiry policy: %#v", defaultExpiry)
	}
	req(http.MethodGet, admin+"/settings/expiry", "", "", 401)
	n := req("POST", admin+"/nodes", token, `{"name":"test","type":"kvm","url":"http://127.0.0.1:1234","apiKey":"hidden-test-key"}`, 201)
	if strings.Contains(n.Body.String(), "hidden-test-key") {
		t.Fatal("node API key returned")
	}
	nodeID := businessID(t, asMap(n)["id"])
	req(http.MethodPut, admin+"/settings/expiry", token, fmt.Sprintf(`{"enabled":true,"action":"disconnect","gracePeriodHours":36,"rules":[{"nodeId":%s,"enabled":true,"action":"shutdown","gracePeriodHours":12}]}`, nodeID), 200)
	req(http.MethodPut, admin+"/settings/expiry", token, `{"enabled":true,"action":"disconnect","stopAfterDays":7,"deleteAfterDays":7}`, 400)
	req(http.MethodPut, admin+"/settings/expiry", token, fmt.Sprintf(`{"enabled":true,"action":"disconnect","stopAfterDays":7,"deleteAfterDays":14,"rules":[{"nodeId":%s,"enabled":true,"action":"shutdown","stopAfterDays":1,"deleteAfterDays":8}]}`, nodeID), 200)
	saved := asMap(req(http.MethodGet, admin+"/settings/expiry", token, "", 200))
	override := saved["rules"].([]any)[0].(map[string]any)
	if saved["stopAfterDays"] != float64(7) || saved["deleteAfterDays"] != float64(14) || saved["deleteFrom"] == nil ||
		override["stopAfterDays"] != float64(1) || override["deleteAfterDays"] != float64(8) || override["deleteFrom"] == nil {
		t.Fatalf("unexpected saved expiry policy: %v", saved)
	}
	req(http.MethodPut, admin+"/settings/expiry", token, `{"enabled":true,"action":"delete","gracePeriodHours":12,"rules":[]}`, 400)
	customer := asMap(req("POST", admin+"/customers", token, `{"username":"alice","displayName":"Alice","password":"sample-user"}`, 201))
	job := asMap(req("POST", admin+"/instances", token, fmt.Sprintf(`{"name":"vm-one","nodeId":%s,"os":"noble","osType":"ubuntu","cpu":2,"memoryMB":1024,"diskGB":20,"osPassword":"sample-operating-system","panelPassword":"sample-panel"}`, nodeID), 202))
	id := businessID(t, job["instanceId"])
	jobID := businessID(t, job["id"])
	req(http.MethodPut, admin+"/instances/"+id+"/expiry", token, `{"expiresAt":"2027-01-01T00:00:00Z"}`, 204)
	req(http.MethodPut, admin+"/instances/"+id+"/expiry", "", `{"expiresAt":null}`, 401)
	req(http.MethodPost, admin+"/instances/"+id+"/expiry/release", token, `{"restore":true}`, 409)
	adminTaskRows := req("GET", admin+"/instances/"+id+"/tasks", token, "", 200)
	if !strings.Contains(adminTaskRows.Body.String(), `"id":`+jobID) {
		t.Fatalf("admin task history does not include the create task: %s", adminTaskRows.Body)
	}
	user := asMap(req("POST", portal+"/login", "", `{"mode":"customer","username":"alice","password":"sample-user"}`, 200))["token"].(string)
	req("GET", portal+"/instances/"+id, user, "", 404)
	assigned := asMap(req("POST", admin+"/instances/"+id+"/assignment", token, fmt.Sprintf(`{"customerId":%s}`, businessID(t, customer["id"])), 200))
	if assigned["customerId"] != customer["id"] {
		t.Fatalf("assignment response = %#v", assigned)
	}
	req("GET", portal+"/instances/"+id, user, "", 200)
	req("GET", admin+"/nodes", user, "", 403)
	req("POST", "/api/callback/index", "", `{}`, 401)
	if err := s.Callback(context.Background(), jobID, "create", true); err != nil {
		t.Fatal(err)
	}
	vm := asMap(req("POST", portal+"/login", "", `{"mode":"instance","username":"vm-one","password":"sample-panel"}`, 200))["token"].(string)
	req("POST", portal+"/instances/"+id+"/actions", vm, `{"action":"stop"}`, 202)
	req("POST", portal+"/logout", vm, "", 204)
	req("GET", portal+"/instances", vm, "", 401)
}

func TestQZCallbackAcceptsSignedLegacyFormAndCompletesTask(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/callback.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	service := master.New(db, fixture{})
	if err := service.Bootstrap(ctx, "admin", "sample-admin"); err != nil {
		t.Fatal(err)
	}
	node, err := service.AddNode(ctx, master.Node{
		Name: "test", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "node-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := service.Create(ctx, master.Instance{
		Name: "vm-callback", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20,
	}, "sample-system", "sample-panel")
	if err != nil {
		t.Fatal(err)
	}

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKey})
	now := time.Unix(1796400001, 0).UTC()
	router := httpapi.New(service, httpapi.Config{
		CallbackPublicKey: publicKeyPEM,
		Now:               func() time.Time { return now },
	})

	timestamp := fmt.Sprint(now.Unix())
	digest := sha1.Sum([]byte(timestamp))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA1, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"action":         {"create_vps"},
		"callback_param": {task.CallbackKey},
		"state":          {"1"},
		"data":           {`{"code":200,"msg":"created"}`},
		"timestamp":      {timestamp},
		"sign":           {base64.StdEncoding.EncodeToString(signature)},
	}
	for _, malformed := range []string{`{}`, `{"code":null}`, `{"code":"invalid"}`} {
		form.Set("data", malformed)
		request := httptest.NewRequest(http.MethodPost, "/api/callback/index", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		stored, err := db.Task(ctx, task.ID)
		if response.Code != http.StatusBadRequest || err != nil || stored.State != "pending" {
			t.Fatalf("malformed signed receipt finished task: %d %s, task=%+v err=%v", response.Code, response.Body, stored, err)
		}
	}
	form.Set("data", `{"code":200,"msg":"created"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/callback/index", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("callback status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	var envelope struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != 200 {
		t.Fatalf("QZ callback response = %+v", envelope)
	}
	report := map[string]string{}
	for key := range form {
		report[key] = form.Get(key)
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/callback", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("KVM default callback status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	tasks, err := service.Tasks(ctx, master.Principal{Kind: "admin"}, "")
	if err != nil || len(tasks) != 1 || tasks[0].State != "succeeded" {
		t.Fatalf("callback task state = %#v, %v", tasks, err)
	}
	instance, err := service.Get(ctx, master.Principal{Kind: "admin"}, task.InstanceID)
	if err != nil || instance.State != "running" {
		t.Fatalf("callback instance state = %#v, %v", instance, err)
	}

	failedTask, err := service.Create(ctx, master.Instance{
		Name: "vm-callback-fail", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20,
	}, "pending-password", "panel-secret")
	if err != nil {
		t.Fatal(err)
	}
	form.Set("callback_param", failedTask.CallbackKey)
	form.Set("data", `{"code":0,"msg":"镜像文件不存在 (node-secret, pending-password, panel-secret)"}`)
	request = httptest.NewRequest(http.MethodPost, "/api/callback/index", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	stored, err := db.Task(ctx, failedTask.ID)
	if response.Code != http.StatusOK || err != nil || stored.State != "failed" || stored.Message != "镜像文件不存在 ([redacted], [redacted], [redacted])" {
		t.Fatalf("failure callback lost node reason or leaked credentials: status=%d task=%+v err=%v", response.Code, stored, err)
	}
}
