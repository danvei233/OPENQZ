// Package hostpipe connects the desktop app to the existing service runtime.
package hostpipe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const ServiceName = "openqz-host-controller"
const pipeName = `\\.\pipe\OpenQZ-HyperV-Panel-v1`
const workerPipeName = pipeName + "-worker"

var adminPipe = &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)"}

// The desktop authenticates the public pipe against the Windows service PID.
// Keep that pipe on the supervisor and authenticate each new worker connection.
func ForwardWorker(pid func() uint32, log func(error)) (func(), error) {
	return forwardWorker(pipeName, workerPipeName, adminPipe, pid, log)
}

func forwardWorker(front, worker string, cfg *winio.PipeConfig, pid func() uint32, log func(error)) (func(), error) {
	transport := transportFor(worker, func() (uint32, error) { return pid(), nil })
	closePipe, err := serve(front, cfg, Proxy(transport), log)
	if err != nil {
		return nil, err
	}
	return func() {
		closePipe()
		transport.CloseIdleConnections()
	}, nil
}

func Serve(panel http.Handler, log func(error), worker bool) (func(), error) {
	if worker {
		return serve(workerPipeName, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;SY)"}, panel, log)
	}
	return serve(pipeName, adminPipe, panel, log)
}

func serve(name string, cfg *winio.PipeConfig, panel http.Handler, log func(error)) (func(), error) {
	ln, err := winio.ListenPipe(name, cfg)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: panel, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if err := server.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			log(err)
		}
	}()
	return func() { _ = server.Close() }, nil
}

func Status() (svc.Status, error) {
	m, err := mgr.Connect()
	if err != nil {
		return svc.Status{}, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(ServiceName)
	if err != nil {
		return svc.Status{}, err
	}
	defer s.Close()
	return s.Query()
}

func ManualStart() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(ServiceName)
	if err != nil {
		return err
	}
	defer s.Close()
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_DEMAND_START,
		windows.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil)
}

func Transport() *http.Transport {
	return transportFor(pipeName, func() (uint32, error) {
		status, err := Status()
		return status.ProcessId, err
	})
}

func transportFor(name string, servicePID func() (uint32, error)) *http.Transport {
	return &http.Transport{
		DisableCompression: true, IdleConnTimeout: 20 * time.Second,
		DialContext: func(parent context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(parent, 2*time.Second)
			defer cancel()
			conn, err := winio.DialPipeContext(ctx, name)
			if err != nil {
				return nil, err
			}
			// Reject an impostor that reserved the name while the service was down.
			f, ok := conn.(interface{ Fd() uintptr })
			var pid uint32
			want, err := servicePID()
			if err != nil || !ok || want == 0 || windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &pid) != nil || pid != want {
				conn.Close()
				return nil, errors.New("本机控制台进程与 Windows 服务不匹配")
			}
			return conn, nil
		},
	}
}

func Proxy(transport *http.Transport) http.Handler {
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "controller.local"
			p.Out.Host = "controller.local"
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "本机控制台连接中断，请检查 Windows 服务状态后重试。", 502)
		},
	}
}
