// Package controller starts the dashboard in a local desktop window or browser.
package controller

import (
	"errors"
	"net"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

func localTarget(raw string) (*url.URL, error) {
	fail := errors.New("controller URL must be an HTTP loopback address with an explicit port and root path")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Host == "" || (u.Path != "" && u.EscapedPath() != "/") || u.RawQuery != "" || u.ForceQuery {
		return nil, fail
	}
	ip := net.ParseIP(u.Hostname())
	port, err := strconv.Atoi(u.Port())
	if ip == nil || !ip.IsLoopback() || err != nil || port < 1 || port > 65535 {
		return nil, fail
	}
	if u.Fragment != "" {
		ticket, ok := strings.CutPrefix(u.Fragment, "ticket=")
		if !ok || ticket == "" || strings.IndexFunc(ticket, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_=", r))
		}) >= 0 {
			return nil, fail
		}
	}
	u.Path = "/"
	return u, nil
}

func OpenBrowser(raw string) error {
	u, err := localTarget(raw)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u.String())
	case "darwin":
		cmd = exec.Command("open", u.String())
	default:
		cmd = exec.Command("xdg-open", u.String())
	}
	return cmd.Run()
}
