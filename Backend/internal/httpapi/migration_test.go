package httpapi_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type migrationFixture struct{ fixture }

func (migrationFixture) Migrate(_ context.Context, _, _ master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	return master.NodeResult{Pending: true}, nil
}
func (migrationFixture) CancelMigration(_ context.Context, _, _ master.Node, _ master.Instance, _ string) error {
	return nil
}

func TestMigrationSignedProgressAndFinalCallback(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/migration.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, migrationFixture{})
	source, err := service.AddNode(ctx, master.Node{Name: "source", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://127.0.0.1:1235", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	create, err := service.Create(ctx, master.Instance{Name: "migration-test", NodeID: source.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "test-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, create.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	task, err := service.Migrate(ctx, master.Principal{Kind: "admin"}, create.InstanceID, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rawPublic, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	router := httpapi.New(service, httpapi.Config{CallbackPublicKey: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rawPublic}), Now: func() time.Time { return now }})
	timestamp := fmt.Sprint(now.Unix())
	digest := sha1.Sum([]byte(timestamp))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	callback := func(state, data string) {
		form := url.Values{"action": {"migrate"}, "state": {state}, "callback_param": {task.CallbackKey}, "timestamp": {timestamp}, "sign": {base64.StdEncoding.EncodeToString(signature)}, "data": {data}}
		request := httptest.NewRequest(http.MethodPost, "/api/callback/index", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("callback %d: %s", response.Code, response.Body)
		}
	}
	callback("2", `{"step":2,"total":20,"progress":8,"speed":100}`)
	progress, err := db.Task(ctx, task.ID)
	if err != nil || progress.State != "pending" || !strings.Contains(progress.Message, "8/20 GB") {
		t.Fatalf("progress: %+v %v", progress, err)
	}
	instance, err := service.Get(ctx, master.Principal{Kind: "admin"}, task.InstanceID)
	if err != nil || instance.NodeID != source.ID {
		t.Fatalf("source ownership: %+v %v", instance, err)
	}
	callback("1", `{"code":200,"msg":"迁移完成"}`)
	instance, err = service.Get(ctx, master.Principal{Kind: "admin"}, task.InstanceID)
	if err != nil || instance.NodeID != target.ID {
		t.Fatalf("target ownership: %+v %v", instance, err)
	}
}
