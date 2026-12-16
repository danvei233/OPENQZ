package qz

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"openqz/internal/master"
)

func vncResult(node master.Node, instance master.Instance, data, input map[string]any) (map[string]any, error) {
	base, err := url.Parse(node.URL)
	if err != nil || base.Hostname() == "" {
		return nil, errors.New("invalid node URL")
	}
	host := base.Hostname()
	if configured, ok := node.Options["vnc_url"].(string); ok && configured != "" {
		host = configured
	}
	if strings.ContainsAny(host, "/?#@") {
		return nil, errors.New("invalid VNC address")
	}
	if node.Type == "kvm" {
		password, _ := data["vncPasswd"].(string)
		if password == "" {
			return nil, errors.New("node did not return a VNC password")
		}
		return map[string]any{"type": "kvm", "host": host, "token": instance.Name, "password": password}, nil
	}
	guid, _ := data["guid"].(string)
	if guid == "" {
		return nil, errors.New("node did not return a VNC identifier")
	}
	version, _ := responseCode(data["ver"])
	domain, _ := data["domain"].(string)
	if domain != "" && domain != "localhost" && domain != "127.0.0.1" {
		host = domain
	}
	if strings.ContainsAny(host, "/?#@") {
		return nil, errors.New("invalid VNC address")
	}
	scheme := "http"
	secure, _ := input["secure"].(bool)
	if secure && truth(data["https_enable"]) {
		scheme = "https"
	}
	port := 8001
	if scheme == "https" {
		port = 443
	}
	key := "http_port"
	if scheme == "https" {
		key = "https_port"
	}
	if n, ok := responseCode(data[key]); ok && n > 0 && n <= 65535 {
		port = int(n)
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	target := &url.URL{Scheme: scheme, Host: host, Path: "/"}
	switch version {
	case 3:
		path, _ := data["url"].(string)
		relative, err := url.Parse(path)
		if err != nil || relative.IsAbs() || relative.Host != "" || path == "" {
			return nil, errors.New("invalid VNC URL")
		}
		target.Path = "/" + strings.TrimLeft(relative.Path, "/")
		target.RawQuery = relative.RawQuery
	case 2:
		if len(guid) < 9 {
			return nil, errors.New("invalid VNC identifier")
		}
		server := "127.0.0.1"
		configured, _ := node.Options["vnc_url"].(string)
		if configured != "" && configured != base.Hostname() {
			if ip := net.ParseIP(base.Hostname()).To4(); ip != nil {
				server = base64.StdEncoding.EncodeToString(ip)
			}
		}
		target.RawQuery = url.Values{"server": {server}, "vmGuid": {guid}, "password": {"Qz0" + guid[:9]}, "user": {instance.Name}, "connect": {"Connect!"}}.Encode()
	default:
		target.RawQuery = url.Values{"guid": {guid}, "user": {instance.Name}, "host": {"127.0.0.1"}}.Encode()
	}
	return map[string]any{"type": "hyperv", "url": target.String()}, nil
}
