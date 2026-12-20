package httpapi_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestManagedHostPairingAndLiveProbe(t *testing.T) {
	ctx := context.Background()
	key := bytes.Repeat([]byte{91}, 32)
	db, err := store.Open("sqlite", t.TempDir()+"/openqz.db", key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, fixture{})
	if err := s.Bootstrap(ctx, "admin", "sample-admin"); err != nil {
		t.Fatal(err)
	}
	role, err := s.SaveAdmin(ctx, "admin", master.Admin{Username: "node-reader", DisplayName: "Node Reader", Permissions: []string{"nodes.read"}}, "test-reader-password", true)
	if err != nil || role.Username != "node-reader" {
		t.Fatalf("create reader: %v", err)
	}
	area, err := s.SaveResource(ctx, "areas", "", map[string]any{"name": "Area A"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveResource(ctx, "lines", "", map[string]any{"name": "First line", "areaId": area["id"], "sort": 1}, true); err != nil {
		t.Fatal(err)
	}
	line, err := s.SaveResource(ctx, "lines", "", map[string]any{"name": "Line A", "areaId": area["id"], "sort": 2}, true)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := db.HostControl()
	if err != nil {
		t.Fatal(err)
	}
	control, err := hostcontrol.New(repo, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := hostcontrol.NewHub(control, repo)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "acme.json")
	raw, _ := json.Marshal(map[string]any{"command": filepath.Join(dir, "lego"), "directory": dir})
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(httpapi.New(s, httpapi.Config{HostControl: control, HostHub: hub, Certificates: hostcontrol.NewCertificates(configPath, hub)}))
	defer server.Close()
	runCtx, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		hub.Run(runCtx, nil)
	}()
	defer func() {
		cancel()
		hub.Close()
		<-finished
	}()

	request := func(method, path, token string, input any) (int, []byte, error) {
		raw, _ := json.Marshal(input)
		r, err := http.NewRequest(method, server.URL+path, bytes.NewReader(raw))
		if err != nil {
			return 0, nil, err
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := server.Client().Do(r)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		v, err := io.ReadAll(resp.Body)
		return resp.StatusCode, v, err
	}
	require := func(method, path, bearer string, input any, code int, out any) {
		t.Helper()
		status, v, err := request(method, path, bearer, input)
		if err != nil || code != status {
			t.Fatalf("%s %s: status %d, want %d: %s; %v", method, path, status, code, v, err)
		}
		if out != nil && json.Unmarshal(v, out) != nil {
			t.Fatalf("bad response: %s", v)
		}
	}
	login := func(user, password string) string {
		var v struct{ Token string }
		require("POST", "/api/v1/admin/login", "", map[string]string{"username": user, "password": password}, 200, &v)
		return v.Token
	}
	bearer := login("admin", "sample-admin")
	reader := login("node-reader", "test-reader-password")
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var p hostwire.Pairing
	require("POST", hostwire.Enrollment, "", hostwire.Offer{PublicKey: hostwire.Encode(public), Name: "r620-lab", Platform: "hyperv"}, 201, &p)
	if len(p.Code) != 6 || p.PairingID < 1 {
		t.Fatalf("invalid pairing window: %d", p.PairingID)
	}
	proof := map[string]string{"token": p.Token, "signature": hostwire.Encode(ed25519.Sign(private, p.Proof()))}
	badProof := map[string]string{"token": p.Token, "signature": hostwire.Encode(ed25519.Sign(private, []byte("unrelated")))}
	require("POST", hostwire.Proof, "", badProof, 401, nil)
	require("POST", hostwire.Proof, "", proof, 409, nil)
	const base = "/api/v1/admin/managed-hosts"
	require("POST", base+"/pair", reader, map[string]string{"code": p.Code}, 403, nil)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for range 2 {
		wg.Go(func() {
			status, _, _ := request("POST", base+"/pair", bearer, map[string]any{"code": p.Code, "areaId": json.Number(fmt.Sprint(area["id"])), "lineId": json.Number(fmt.Sprint(line["id"]))})
			results <- status
		})
	}
	wg.Wait()
	statusA, statusB := <-results, <-results
	if min(statusA, statusB) != 202 || max(statusA, statusB) != 404 {
		t.Fatalf("expected one claim only, got %d, %d", statusA, statusB)
	}
	var b, repeat hostwire.Binding
	require("POST", hostwire.Proof, "", proof, 200, &b)
	require("POST", hostwire.Proof, "", proof, 200, &repeat)
	if b.HostID <= 0 || b != repeat {
		t.Fatalf("proof did not restore the same binding: %+v; %+v", b, repeat)
	}
	var hosts []hostcontrol.Host
	require("GET", base, reader, nil, 200, &hosts)
	if len(hosts) != 1 || hosts[0].Online || fmt.Sprint(hosts[0].LineID) != line["id"] {
		t.Fatalf("invalid initial placement or state: %+v", hosts)
	}
	nameURL := fmt.Sprintf("%s/%d/name", base, b.HostID)
	rename := map[string]string{"name": " 晋中 · R620 "}
	require("PUT", nameURL, reader, rename, 403, nil)
	require("PUT", nameURL, bearer, rename, 204, nil)
	require("PUT", nameURL, bearer, map[string]string{}, 400, nil)
	require("PUT", nameURL, bearer, map[string]string{"name": strings.Repeat("长", 65)}, 400, nil)
	require("POST", hostwire.Proof, "", proof, 200, &repeat)
	require("GET", base, reader, nil, 200, &hosts)
	if b != repeat || hosts[0].Name != "晋中 · R620" || hosts[0].ReportedName != "r620-lab" || fmt.Sprint(hosts[0].LineID) != line["id"] {
		t.Fatalf("renaming lost host identity or placement: %+v", hosts)
	}
	require("PUT", nameURL, bearer, map[string]string{"name": ""}, 204, nil)
	require("GET", base, reader, nil, 200, &hosts)
	if hosts[0].Name != "r620-lab" {
		t.Fatal("clearing the alias did not restore the reported name")
	}
	certs := base + "/certificates"
	var view hostcontrol.CertificateView
	require("GET", certs, bearer, nil, 200, &view)
	issuerInput := map[string]any{"revision": view.Revision, "email": "test@example.org", "dns": "cloudflare", "environment": map[string]string{"CF_DNS_API_TOKEN": "fake-test-value"}}
	require("PUT", certs+"/issuer", reader, issuerInput, 403, nil)
	require("PUT", certs+"/issuer", bearer, issuerInput, 204, nil)
	require("PUT", certs+"/issuer", bearer, issuerInput, 400, nil)
	certStatus, body, _ := request("GET", certs, bearer, nil)
	if certStatus != 200 || bytes.Contains(body, []byte("fake-test-value")) || json.Unmarshal(body, &view) != nil || !view.Ready {
		t.Fatal("invalid certificate summary")
	}
	endpoint := fmt.Sprintf("%s/%d", certs, b.HostID)
	require("PUT", endpoint, bearer, map[string]any{"revision": view.Revision, "domain": "node.example.org", "port": 8108}, 204, nil)
	require("GET", certs, bearer, nil, 200, &view)
	require("POST", endpoint+"/distribute", bearer, map[string]string{"revision": view.Revision}, 503, nil)
	dial := &websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig.Clone(), HandshakeTimeout: 3 * time.Second}
	dial.TLSClientConfig.MinVersion = tls.VersionTLS12
	handshake := func(kind, signAs, oldSignature string) (*websocket.Conn, string, string) {
		t.Helper()
		ws, _, err := dial.Dial("wss"+strings.TrimPrefix(server.URL, "https")+hostwire.Channel, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		var m hostwire.Message
		if err := ws.ReadJSON(&m); err != nil || m.Kind != "challenge" || m.Binding.Master != b.Master {
			t.Fatalf("challenge: %+v: %v", m, err)
		}
		if oldSignature == "" {
			oldSignature = hostwire.Encode(ed25519.Sign(private, b.Proof(m.Challenge, signAs)))
		}
		if err := ws.WriteJSON(hostwire.Message{Kind: kind, Version: hostwire.Version, Binding: b, Signature: oldSignature}); err != nil {
			t.Fatal(err)
		}
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		return ws, m.Kind, oldSignature
	}
	connect := func(signature string) (*websocket.Conn, string, string) {
		return handshake("authenticate", "authenticate", signature)
	}
	ws, status, signature := connect("")
	defer ws.Close()
	if status != "ready" {
		t.Fatalf("host rejected: %s", status)
	}
	replay, status, _ := connect(signature)
	replay.Close()
	if status != "binding_invalid" {
		t.Fatal("reused challenge signature accepted")
	}
	var ping hostwire.Message
	_ = ws.WriteJSON(hostwire.Message{Kind: "heartbeat", Version: hostwire.Version})
	if err := ws.ReadJSON(&ping); err != nil || ping.Kind != "heartbeat.ack" {
		t.Fatalf("heartbeat: %+v: %v", ping, err)
	}
	probe := make(chan error, 1)
	hostPath := fmt.Sprintf("%s/%d", base, b.HostID)
	require("POST", hostPath+"/resource-ids", reader, map[string]int{"count": 4}, 403, nil)
	require("POST", hostPath+"/resource-ids", bearer, map[string]int{"count": 0}, 400, nil)
	var resourceIDs []int64
	require("POST", hostPath+"/resource-ids", bearer, map[string]int{"count": 4}, 200, &resourceIDs)
	if len(resourceIDs) != 4 {
		t.Fatalf("resource identity count: %v", resourceIDs)
	}
	uniqueIDs := map[int64]bool{}
	for _, id := range resourceIDs {
		if id <= 0 || uniqueIDs[id] {
			t.Fatalf("invalid or duplicate resource identity: %v", resourceIDs)
		}
		uniqueIDs[id] = true
	}
	go func() {
		want := `"host":{"CPUUse":18}`
		status, v, err := request("POST", hostPath+"/sample", reader, nil)
		if err == nil && (status != 200 || !strings.Contains(string(v), want)) {
			err = fmt.Errorf("probe status %d: %s", status, v)
		}
		probe <- err
	}()
	var query hostwire.Message
	if err := ws.ReadJSON(&query); err != nil || query.Kind != "sample.request" || query.RequestID == "" {
		t.Fatalf("read request: %+v: %v", query, err)
	}
	if err := ws.WriteJSON(hostwire.Message{Kind: "sample", Version: hostwire.Version, RequestID: query.RequestID,
		Sample: &hostwire.Sample{At: time.Now(), Host: json.RawMessage(`{"CPUUse":18}`), Instances: json.RawMessage(`[]`)}}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-probe:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("probe response did not reach the API")
	}
	readOperation := func(conn *websocket.Conn) hostwire.Message {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m hostwire.Message
		if err := conn.ReadJSON(&m); err != nil || m.Kind != "operation" || m.Operation == nil {
			t.Fatalf("operation: %+v: %v", m, err)
		}
		return m
	}
	reply := func(conn *websocket.Conn, m hostwire.Message, outcome hostwire.Outcome) {
		t.Helper()
		if err := conn.WriteJSON(hostwire.Message{Kind: "operation.result", Version: hostwire.Version, RequestID: m.RequestID, Outcome: &outcome}); err != nil {
			t.Fatal(err)
		}
	}
	require("POST", hostPath+"/console-session", reader, nil, 403, nil)
	require("POST", hostPath+"/query", bearer, hostwire.Operation{Action: "panel.request"}, 400, nil)
	sessionRequest, _ := http.NewRequest("POST", server.URL+hostPath+"/console-session", nil)
	sessionRequest.Header.Set("Authorization", "Bearer "+bearer)
	sessionResponse, err := server.Client().Do(sessionRequest)
	if err != nil || sessionResponse.StatusCode != 200 || len(sessionResponse.Cookies()) != 1 {
		t.Fatalf("panel session: %v", err)
	}
	var panelSession struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(sessionResponse.Body).Decode(&panelSession); err != nil {
		t.Fatal(err)
	}
	sessionResponse.Body.Close()
	panelResult := make(chan error, 1)
	go func() {
		r, _ := http.NewRequest("GET", server.URL+panelSession.URL+"api/v1/status", nil)
		r.AddCookie(sessionResponse.Cookies()[0])
		response, err := server.Client().Do(r)
		if err != nil {
			panelResult <- err
			return
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err == nil && (response.StatusCode != 200 || string(data) != `{"version":"test"}`) {
			err = fmt.Errorf("panel result: %d %s", response.StatusCode, data)
		}
		panelResult <- err
	}()
	panelQuery := readOperation(ws)
	if panelQuery.Operation.Action != "panel.request" {
		t.Fatal("panel operation was not forwarded")
	}
	panelBody, _ := json.Marshal(map[string]any{"status": 200, "header": map[string][]string{"Content-Type": {"application/json"}}, "body": []byte(`{"version":"test"}`), "more": false})
	reply(ws, panelQuery, hostwire.Outcome{State: "succeeded", Result: panelBody})
	if err := <-panelResult; err != nil {
		t.Fatal(err)
	}
	go func() {
		request, _ := http.NewRequest("GET", server.URL+panelSession.URL+"assets/index.js", nil)
		request.AddCookie(sessionResponse.Cookies()[0])
		response, err := server.Client().Do(request)
		if err == nil {
			response.Body.Close()
			if response.StatusCode != 200 {
				err = fmt.Errorf("panel static asset status %d", response.StatusCode)
			}
		}
		panelResult <- err
	}()
	staticQuery := readOperation(ws)
	var staticForwarded struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(staticQuery.Operation.Params, &staticForwarded); err != nil || staticForwarded.Path != "/assets/index.js" {
		t.Fatalf("panel static asset path: %s", staticQuery.Operation.Params)
	}
	reply(ws, staticQuery, hostwire.Outcome{State: "succeeded", Result: panelBody})
	if err := <-panelResult; err != nil {
		t.Fatal(err)
	}
	assetRequest, _ := http.NewRequest("GET", server.URL+panelSession.URL+"asset-key", nil)
	assetRequest.AddCookie(sessionResponse.Cookies()[0])
	assetResponse, err := server.Client().Do(assetRequest)
	if err != nil {
		t.Fatal(err)
	}
	var asset struct {
		Key    string `json:"key"`
		PVEKey string `json:"pveKey"`
	}
	if assetResponse.StatusCode != 200 || json.NewDecoder(assetResponse.Body).Decode(&asset) != nil || len(asset.Key) != 64 || len(asset.PVEKey) != 64 || asset.Key == asset.PVEKey {
		t.Fatal("failed to issue plugin asset key")
	}
	assetResponse.Body.Close()
	go func() {
		response, err := server.Client().Get(server.URL + panelSession.URL + "assets/" + asset.Key + "/plugin-ui/test/plugin.js")
		if err != nil {
			panelResult <- err
			return
		}
		response.Body.Close()
		if response.StatusCode != 200 {
			panelResult <- fmt.Errorf("plugin asset status %d", response.StatusCode)
			return
		}
		panelResult <- nil
	}()
	assetQuery := readOperation(ws)
	var forwarded struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(assetQuery.Operation.Params, &forwarded); err != nil || forwarded.Path != "/plugin-ui/test/plugin.js" {
		t.Fatalf("plugin asset path: %s", assetQuery.Operation.Params)
	}
	reply(ws, assetQuery, hostwire.Outcome{State: "succeeded", Result: panelBody})
	if err := <-panelResult; err != nil {
		t.Fatal(err)
	}
	blocked, err := server.Client().Get(server.URL + panelSession.URL + "assets/" + asset.Key + "/api/v1/status")
	if err != nil || blocked.StatusCode != 404 {
		t.Fatal("asset key granted access outside plugin resources")
	}
	blocked.Body.Close()
	for _, path := range []string{
		"assets/" + asset.Key + "/integrations/pve/",
		"assets/" + asset.PVEKey + "/plugin-ui/test/plugin.js",
		"integrations/pve/",
	} {
		r, _ := http.NewRequest("GET", server.URL+panelSession.URL+path, nil)
		r.AddCookie(sessionResponse.Cookies()[0])
		res, err := server.Client().Do(r)
		if err != nil || (res.StatusCode != 401 && res.StatusCode != 404) {
			t.Fatal("PVE and general panel sessions were not isolated")
		}
		res.Body.Close()
	}
	go func() {
		r, _ := http.NewRequest("PUT", server.URL+panelSession.URL+"assets/"+asset.PVEKey+"/integrations/pve/api2/extjs/test", strings.NewReader("fixture=1"))
		r.Header.Set("Origin", "null")
		r.Header.Set("X-OpenQZ-PVE-Ticket", "fixture-ticket")
		r.Header.Set("CSRFPreventionToken", "fixture-csrf")
		r.AddCookie(sessionResponse.Cookies()[0])
		res, err := server.Client().Do(r)
		if err == nil {
			res.Body.Close()
			if res.StatusCode != 200 || res.Header.Get("Access-Control-Allow-Origin") != "null" {
				err = fmt.Errorf("PVE API status %d", res.StatusCode)
			}
		}
		panelResult <- err
	}()
	pveQuery := readOperation(ws)
	var pveRequest struct{ Path, PVETicket, PVECSRF string }
	if json.Unmarshal(pveQuery.Operation.Params, &pveRequest) != nil || pveRequest.PVETicket != "fixture-ticket" || pveRequest.PVECSRF != "fixture-csrf" || pveRequest.Path != "/integrations/pve/api2/extjs/test" || bytes.Contains(pveQuery.Operation.Params, []byte(sessionResponse.Cookies()[0].Value)) {
		t.Fatal("incorrect PVE credentials in panel relay")
	}
	reply(ws, pveQuery, hostwire.Outcome{State: "succeeded", Result: panelBody})
	if err := <-panelResult; err != nil {
		t.Fatal(err)
	}
	uploadResult := make(chan error, 1)
	go func() {
		request, _ := http.NewRequest("PUT", server.URL+panelSession.URL+"api/v1/plugins/example/logo", bytes.NewReader(bytes.Repeat([]byte("x"), 150<<10)))
		request.AddCookie(sessionResponse.Cookies()[0])
		request.Header.Set("Origin", server.URL)
		response, err := server.Client().Do(request)
		if err == nil {
			response.Body.Close()
			if response.StatusCode != 200 {
				err = fmt.Errorf("upload status %d", response.StatusCode)
			}
		}
		uploadResult <- err
	}()
	firstUpload := readOperation(ws)
	reply(ws, firstUpload, hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`{"status":100,"header":{},"body":null,"more":false}`)})
	lastUpload := readOperation(ws)
	var firstChunk, lastChunk struct {
		UploadID     string `json:"uploadId"`
		UploadOffset int    `json:"uploadOffset"`
		UploadMore   bool   `json:"uploadMore"`
		Body         []byte `json:"body"`
	}
	_ = json.Unmarshal(firstUpload.Operation.Params, &firstChunk)
	_ = json.Unmarshal(lastUpload.Operation.Params, &lastChunk)
	if firstChunk.UploadID == "" || firstChunk.UploadID != lastChunk.UploadID || !firstChunk.UploadMore || lastChunk.UploadMore || lastChunk.UploadOffset != len(firstChunk.Body) || len(firstChunk.Body)+len(lastChunk.Body) != 150<<10 {
		t.Fatal("invalid upload chunk sequence")
	}
	reply(ws, lastUpload, hostwire.Outcome{State: "succeeded", Result: panelBody})
	if err := <-uploadResult; err != nil {
		t.Fatal(err)
	}
	queried := make(chan error, 1)
	const providerError = "Hyper-V: Access is denied. HRESULT 0x80070005 <native>"
	go func() {
		status, v, err := request("POST", hostPath+"/query", reader, hostwire.Operation{Action: "get", InstanceID: 7})
		var outcome hostwire.Outcome
		if err == nil && (status != 200 || json.Unmarshal(v, &outcome) != nil || outcome.State != "failed" || outcome.Error != providerError) {
			err = fmt.Errorf("raw provider error lost: HTTP %d %s", status, v)
		}
		queried <- err
	}()
	q := readOperation(ws)
	if q.Operation.Action != "get" || q.Operation.InstanceID != 7 || q.Operation.TaskID != 0 {
		t.Fatalf("invalid query: %+v", q)
	}
	reply(ws, q, hostwire.Outcome{State: "failed", Error: providerError})
	if err := <-queried; err != nil {
		t.Fatal(err)
	}
	newKey := func() string {
		t.Helper()
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			t.Fatal(err)
		}
		return hostwire.Encode(key[:])
	}
	input := map[string]any{"key": newKey(), "operation": hostwire.Operation{Action: "power", InstanceID: 7, Params: json.RawMessage(`{"action":"pause"}`)}}
	require("POST", hostPath+"/tasks", reader, input, 403, nil)
	require("POST", hostPath+"/query", bearer, input["operation"], 400, nil)
	var task, same hostcontrol.Task
	require("POST", hostPath+"/tasks", bearer, input, 202, &task)
	require("POST", hostPath+"/tasks", bearer, input, 202, &same)
	if task.ID <= 0 || same.ID != task.ID {
		t.Fatalf("request key was not idempotent: %+v %+v", task, same)
	}
	conflict := map[string]any{"key": input["key"], "operation": hostwire.Operation{Action: "power", InstanceID: 7, Params: json.RawMessage(`{"action":"resume"}`)}}
	require("POST", hostPath+"/tasks", bearer, conflict, 409, nil)
	mutation := readOperation(ws)
	if mutation.Operation.TaskID != task.ID || mutation.Operation.InstanceID != 7 {
		t.Fatalf("task identity lost: %+v", mutation)
	}
	// Lose the transport after dispatch. The durable task must be delivered again
	// with the same ID so the provider can join execution or replay its ledger.
	ws.Close()
	ws, status, _ = connect("")
	defer ws.Close()
	if status != "ready" {
		t.Fatalf("reconnect: %s", status)
	}
	retry := readOperation(ws)
	if retry.Operation.TaskID != task.ID || retry.RequestID == mutation.RequestID {
		t.Fatalf("reconnect did not retain task identity: %+v", retry)
	}
	reply(ws, retry, hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`{"state":"Paused"}`)})
	deadline := time.Now().Add(3 * time.Second)
	for {
		require("GET", fmt.Sprintf("%s/tasks/%d", hostPath, task.ID), reader, nil, 200, &same)
		if same.State == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task did not complete automatically: %+v", same)
		}
		time.Sleep(10 * time.Millisecond)
	}
	require("POST", hostPath+"/tasks", bearer, input, 202, &same)
	if same.ID != task.ID || same.State != "succeeded" || string(same.Result) != `{"state":"Paused"}` {
		t.Fatalf("completed task did not replay: %+v", same)
	}
	require("DELETE", hostPath, reader, nil, 403, nil)
	require("DELETE", hostPath, bearer, nil, 204, nil)
	if err := ws.ReadJSON(new(hostwire.Message)); err == nil {
		t.Fatal("revocation left the old socket open")
	}
	denied, status, _ := connect("")
	denied.Close()
	if status != "binding_invalid" {
		t.Fatal("revocation did not reject reconnect")
	}
	require("POST", hostwire.Proof, "", proof, 401, nil)

	// A local administrator can release this host, using a distinct proof
	// that even a valid login signature cannot substitute for.
	public, private, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	require("POST", hostwire.Enrollment, "", hostwire.Offer{PublicKey: hostwire.Encode(public), Name: "r620-lab", Platform: "hyperv"}, 201, &p)
	require("POST", base+"/pair", bearer, map[string]string{"code": p.Code}, 202, nil)
	proof = map[string]string{"token": p.Token, "signature": hostwire.Encode(ed25519.Sign(private, p.Proof()))}
	require("POST", hostwire.Proof, "", proof, 200, &b)
	for _, tc := range []struct{ kind, purpose, want string }{
		{"unbind", "authenticate", "binding_invalid"},
		{"verify", "verify", "ready"},
		{"unbind", "unbind", "unbound"},
		{"verify", "verify", "binding_invalid"},
	} {
		session, got, _ := handshake(tc.kind, tc.purpose, "")
		session.Close()
		if got != tc.want {
			t.Fatalf("request %s signed for %s: got %s, want %s", tc.kind, tc.purpose, got, tc.want)
		}
	}
}
