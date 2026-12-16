package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestPluginPackageAllowsHyphenatedCustomPagePlugins(t *testing.T) {
	for _, pkg := range []string{"com.openqz.hyperv.port-mapping", "com.openqz.hyperv.web-site"} {
		if !pluginPackage.MatchString(pkg) {
			t.Errorf("custom page package rejected: %s", pkg)
		}
	}
}

func TestServeChunksAndNeverRepeatsMutation(t *testing.T) {
	calls := 0
	body := bytes.Repeat([]byte("a"), ChunkSize+17)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(body)
	})
	request := Request{Method: "GET", Path: "/asset"}
	raw, _ := json.Marshal(request)
	value, err := Serve(context.Background(), h, raw)
	if err != nil {
		t.Fatal(err)
	}
	var first Response
	if err := json.Unmarshal(value, &first); err != nil || !first.More || len(first.Body) != ChunkSize {
		t.Fatalf("first chunk: %+v, %v", first, err)
	}
	request.Offset = len(first.Body)
	raw, _ = json.Marshal(request)
	value, err = Serve(context.Background(), h, raw)
	if err != nil {
		t.Fatal(err)
	}
	var second Response
	if err := json.Unmarshal(value, &second); err != nil || second.More || !bytes.Equal(append(first.Body, second.Body...), body) {
		t.Fatalf("second chunk is invalid: %v", err)
	}
	request.Method = "POST"
	raw, _ = json.Marshal(request)
	if _, err := Serve(context.Background(), h, raw); err == nil || calls != 2 {
		t.Fatal("mutation was replayed")
	}
}

func TestBridgeReassemblesUploadBeforeMutation(t *testing.T) {
	bridge := &Bridge{}
	calls := 0
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if string(body) != "firstsecond" {
			t.Errorf("unexpected body %q", body)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	req := Request{Method: "PUT", Path: "/api/v1/plugins/example/logo", UploadID: "0123456789abcdef0123456789abcdef", Body: []byte("first"), UploadMore: true}
	raw, _ := json.Marshal(req)
	if _, err := bridge.Serve(context.Background(), h, raw); err != nil || calls != 0 {
		t.Fatalf("first chunk: %v", err)
	}
	req.Body, req.UploadOffset, req.UploadMore = []byte("second"), 5, false
	raw, _ = json.Marshal(req)
	if _, err := bridge.Serve(context.Background(), h, raw); err != nil || calls != 1 {
		t.Fatalf("final chunk: %v", err)
	}
	if _, err := bridge.Serve(context.Background(), h, raw); err == nil || calls != 1 {
		t.Fatal("replayed final chunk")
	}
}
