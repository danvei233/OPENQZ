package pve

import (
	"bytes"
	"crypto/tls"
	_ "embed"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const webPath = "/integrations/pve"
const webHost = "127.0.0.1:8006"

//go:embed web_proxy.js
var webShim string

var webPrefix = regexp.MustCompile(`^/host-console/[1-9][0-9]*/assets/[a-f0-9]{64}$`)
var webOrigin = regexp.MustCompile(`^https?://[a-zA-Z0-9.:\[\]-]+$`)

// The local pveproxy certificate usually names the node, not 127.0.0.1.
// Verify the exact leaf from pmxcfs, rereading on each new TLS connection so
// a certificate renewal needs no controller restart.
func verifyWebCert(state tls.ConnectionState) error {
	data, err := os.ReadFile("/etc/pve/local/pveproxy-ssl.pem")
	if os.IsNotExist(err) {
		data, err = os.ReadFile("/etc/pve/local/pve-ssl.pem")
	}
	if err != nil {
		return err
	}
	cert, _ := pem.Decode(data)
	if cert == nil || cert.Type != "CERTIFICATE" || len(state.PeerCertificates) == 0 || !bytes.Equal(cert.Bytes, state.PeerCertificates[0].Raw) {
		return errors.New("PVE Web 证书与本机配置不匹配")
	}
	return nil
}

func NewWebProxy() http.Handler {
	return webProxy{&http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // DNS verification replaced by local certificate pinning above.
			VerifyConnection:   verifyWebCert,
		},
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 35 * time.Second,
		IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: 12,
	}}
}

type webProxy struct{ transport http.RoundTripper }

func (p webProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix, origin := r.Header.Get("X-OpenQZ-Panel-Prefix"), r.Header.Get("X-OpenQZ-Panel-Origin")
	if !webPrefix.MatchString(prefix) || !webOrigin.MatchString(origin) {
		http.Error(w, "请从宿主机管理面板进入 PVE Web", http.StatusForbidden)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, webPath)
	if !ok || !strings.HasPrefix(path, "/") || strings.Contains(path, "//") || strings.ContainsAny(path, "\\\x00\r\n") || strings.Contains(path+"/", "/../") || strings.Contains(path+"/", "/./") {
		http.Error(w, "无效的 PVE Web 路径", http.StatusBadRequest)
		return
	}
	api := strings.HasPrefix(path, "/api2/")
	if r.Method != http.MethodGet && !(api && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete)) {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	target := url.URL{Scheme: "https", Host: webHost, Path: path, RawQuery: r.URL.RawQuery}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, "无效的 PVE Web 请求", http.StatusBadRequest)
		return
	}
	// Only forward the isolated frame's PVE login. The master's cookies,
	// credentials and the capability URL must never reach pveproxy.
	req.ContentLength = r.ContentLength
	if api {
		req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		req.Header.Set("Origin", "https://"+webHost)
		req.Header.Set("Referer", "https://"+webHost+"/")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if value := r.Header.Get("CSRFPreventionToken"); value != "" {
			req.Header.Set("CSRFPreventionToken", value)
		}
		if value := r.Header.Get("X-OpenQZ-PVE-Ticket"); value != "" {
			cookie := &http.Cookie{Name: "PVEAuthCookie", Value: value}
			if cookie.Valid() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			req.AddCookie(cookie)
		}
	}
	// RoundTrip does not follow redirects, even for a login POST.
	res, err := p.transport.RoundTrip(req)
	if err != nil {
		http.Error(w, "无法验证或连接本机 PVE Web 服务", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		http.Error(w, "PVE Web 不支持外部登录重定向", http.StatusBadGateway)
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, (16<<20)+1))
	if err != nil || len(data) > 16<<20 {
		http.Error(w, "读取 PVE Web 响应失败或超过 16 MiB", http.StatusBadGateway)
		return
	}
	base := origin + prefix + webPath + "/"
	contentType := res.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(contentType, "text/html"):
		data, err = rewriteWebHTML(data, base)
		if err != nil {
			http.Error(w, "无法读取 PVE Web 页面", http.StatusBadGateway)
			return
		}
	case strings.HasPrefix(contentType, "text/css"):
		data = []byte(strings.NewReplacer("url(/", "url("+base, "url(\"/", "url(\""+base, "url('/", "url('"+base).Replace(string(data)))
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-downloads; frame-ancestors 'self'; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' "+base+"; style-src 'unsafe-inline' "+base+"; img-src data: blob: "+base+"; font-src data: "+base+"; connect-src "+base+"; base-uri "+base+"; form-action "+base)
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(data)
}

func rewriteWebHTML(raw []byte, base string) ([]byte, error) {
	doc, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		for i, a := range n.Attr {
			if (a.Key == "src" || a.Key == "href" || a.Key == "action") && strings.HasPrefix(a.Val, "/") && !strings.HasPrefix(a.Val, "//") {
				n.Attr[i].Val = base + a.Val[1:]
			}
		}
		if n.Data == "head" {
			script := &html.Node{Type: html.ElementNode, Data: "script"}
			script.AppendChild(&html.Node{Type: html.TextNode, Data: webShim})
			n.InsertBefore(script, n.FirstChild)
			n.InsertBefore(&html.Node{Type: html.ElementNode, Data: "base", Attr: []html.Attribute{{Key: "href", Val: base}}}, script)
		}
	}
	var out bytes.Buffer
	err = html.Render(&out, doc)
	return out.Bytes(), err
}
