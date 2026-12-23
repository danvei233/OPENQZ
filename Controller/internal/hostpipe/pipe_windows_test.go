package hostpipe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Microsoft/go-winio"
)

func TestSupervisorForwardsOnlyToCurrentWorker(t *testing.T) {
	front := fmt.Sprintf(`\\.\pipe\OpenQZ-Supervisor-Test-%d`, os.Getpid())
	worker := front + "-worker"
	var pid atomic.Uint32
	closeWorker, err := serve(worker, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.URL.Path)
	}), func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer closeWorker()
	closeProxy, err := forwardWorker(front, worker, nil, pid.Load, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer closeProxy()
	tr := transportFor(front, func() (uint32, error) { return uint32(os.Getpid()), nil })
	defer tr.CloseIdleConnections()
	for _, id := range []uint32{0, 1, uint32(os.Getpid())} {
		pid.Store(id)
		w := httptest.NewRecorder()
		Proxy(tr).ServeHTTP(w, httptest.NewRequest("GET", "http://controller.local/api/v1/status", nil))
		if id != uint32(os.Getpid()) && w.Code != 502 {
			t.Fatalf("accepted unverified worker %d: %d", id, w.Code)
		}
		if id == uint32(os.Getpid()) && (w.Code != 200 || w.Body.String() != "/api/v1/status") {
			t.Fatalf("failed to reach verified worker: %d %s", w.Code, w.Body)
		}
	}
}

func TestPanelPipeAuthenticatesServer(t *testing.T) {
	// The test pipe belongs to the current user; the service uses a separate
	// admin-only descriptor, which would require elevation on a developer PC.
	name := fmt.Sprintf(`\\.\pipe\OpenQZ-Test-%d`, os.Getpid())
	listener, err := winio.ListenPipe(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.RequestURI(), b)
	})}
	go server.Serve(listener)
	defer server.Close()
	for _, pid := range []uint32{1, uint32(os.Getpid())} {
		transport := transportFor(name, func() (uint32, error) { return pid, nil })
		defer transport.CloseIdleConnections()
		req := httptest.NewRequestWithContext(context.Background(), "POST", "http://wails.localhost/api/test?x=2", strings.NewReader(`{"name":"vm"}`))
		w := httptest.NewRecorder()
		Proxy(transport).ServeHTTP(w, req)
		if pid == 1 && w.Code != 502 {
			t.Fatalf("wrong service accepted: %d", w.Code)
		}
		if pid != 1 && (w.Code != 200 || w.Body.String() != `POST /api/test?x=2 {"name":"vm"}`) {
			t.Fatalf("request failed: %d %s", w.Code, w.Body)
		}
	}
}
