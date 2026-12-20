package hyperv

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSitesShareListenersAndRoutePerRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gateway webGateway
	// Keep both gateway ports reserved while httptest allocates its own
	// listeners. Closing each probe immediately lets a backend reuse it.
	reserve := func() net.Listener {
		l, err := net.Listen("tcp4", ":0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	httpPort, httpsPort := reserve(), reserve()
	a := webForward{
		HostPort:      uint16(httpPort.Addr().(*net.TCPAddr).Port),
		HTTPSHostPort: uint16(httpsPort.Addr().(*net.TCPAddr).Port),
		ID:            1, InstanceID: 100, Domain: "one.test",
	}
	b := a
	b.ID = 2
	b.InstanceID = 200
	b.Domain = "two.test"
	for _, row := range []webForward{a, b} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil && (r.Header.Get("X-Forwarded-For") != "127.0.0.1" || r.Header.Get("X-Real-IP") != "127.0.0.1" || r.Header.Get("X-Forwarded-Host") != r.Host || r.Header.Get("X-Forwarded-Proto") != "http") {
				t.Error(r.Header)
			}
			_, _ = fmt.Fprintf(w, "%s %s %s", row.Domain, r.Host, r.URL.RequestURI())
		})
		plain := httptest.NewServer(handler)
		defer plain.Close()
		secure := httptest.NewTLSServer(handler)
		defer secure.Close()
		if row.ID == a.ID {
			_ = httpPort.Close()
			_ = httpsPort.Close()
		}
		if err := gateway.publish(ctx, row, uint16(plain.Listener.Addr().(*net.TCPAddr).Port), uint16(secure.Listener.Addr().(*net.TCPAddr).Port)); err != nil {
			t.Fatal(err)
		}
	}
	alias := a
	alias.ID = 3
	if gateway.publish(ctx, alias, 1, 2) == nil {
		t.Fatal("duplicate domain accepted")
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	request := func(name string, status int) {
		t.Helper()
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/a?x=1", a.HostPort), nil)
		req.Host = name + ":80"
		req.Header.Set("X-Forwarded-For", "spoof")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != status || status == 200 && string(raw) != webDomain(name)+" "+req.Host+" /a?x=1" {
			target, _ := gateway.ports[a.HostPort].lookup(webDomain(name))
			t.Fatalf("%s via %s: %d %s", name, target.addr, res.StatusCode, raw)
		}
	}
	request("OnE.test", 200)
	request("two.test", 200)
	request("unknown.test", 421)
	for _, name := range []string{"one.test", "two.test", "other.test"} {
		tlsClient := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: name}}}
		req, _ := http.NewRequest("GET", fmt.Sprintf("https://127.0.0.1:%d/tls", a.HTTPSHostPort), nil)
		req.Host = name
		res, err := tlsClient.Do(req)
		if name == "other.test" {
			if err == nil {
				t.Fatal("unknown SNI accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		tlsClient.CloseIdleConnections()
		if string(raw) != name+" "+name+" /tls" {
			t.Fatal(string(raw))
		}
	}
	occupied := reserve()
	edited := a
	edited.HTTPSHostPort = uint16(occupied.Addr().(*net.TCPAddr).Port)
	if gateway.publish(ctx, edited, 1, 2) == nil {
		t.Fatal("existing service was displaced")
	}
	gateway.removeExcept(edited, a)
	request("one.test", 200)
	request("two.test", 200)
	_ = occupied.Close()
	target, ok := gateway.ports[a.HostPort].lookup(a.Domain)
	if !ok {
		t.Fatal("old route was lost after conflict")
	}
	port, err := net.ResolveTCPAddr("tcp4", target.addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.publish(ctx, edited, uint16(port.Port), 2); err != nil {
		t.Fatal(err)
	}
	gateway.removeExcept(a, edited)
	request("one.test", 200)
	request("two.test", 200)
	if _, ok := gateway.ports[a.HTTPSHostPort].lookup(a.Domain); ok {
		t.Fatal("stale TLS route")
	}
	swapped := edited
	swapped.HostPort, swapped.HTTPSHostPort = edited.HTTPSHostPort, edited.HostPort
	gateway.removeExcept(edited, swapped)
	request("one.test", 421)
	request("two.test", 200)
	gateway.remove(b)
	if len(gateway.ports) != 0 {
		t.Fatal("rollback kept listeners bound to the wrong protocols")
	}
}
