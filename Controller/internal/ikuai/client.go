package ikuai

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

type Config struct {
	URL            string `json:"url"`
	Username       string `json:"username"`
	Password       string `json:"-"`
	TLSFingerprint string `json:"tlsFingerprint"`
}
type StoredConfig struct {
	URL            string `json:"url"`
	Username       string `json:"username"`
	TLSFingerprint string `json:"tlsFingerprint"`
}
type Client struct {
	cfg      Config
	base     *url.URL
	http     *http.Client
	mu       sync.Mutex
	loggedIn bool
	assets   map[string]routerAsset
}

func New(c Config) (*Client, error) {
	u, e := url.Parse(c.URL)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || c.Username == "" || c.Password == "" {
		return nil, domain.ErrRouterConfig
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if c.TLSFingerprint != "" {
		if u.Scheme != "https" {
			return nil, domain.ErrRouterHTTPS
		}
		pin, e := hex.DecodeString(strings.ReplaceAll(c.TLSFingerprint, ":", ""))
		if e != nil || len(pin) != 32 {
			return nil, domain.ErrRouterFingerprint
		}
		tr.TLSClientConfig.InsecureSkipVerify = true
		tr.TLSClientConfig.VerifyConnection = func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 0 {
				return domain.ErrRouterCertificate
			}
			v := sha256.Sum256(s.PeerCertificates[0].Raw)
			if subtle.ConstantTimeCompare(pin, v[:]) != 1 {
				return domain.ErrRouterTrust
			}
			return nil
		}
	}
	jar, e := cookiejar.New(nil)
	if e != nil {
		return nil, e
	}
	return &Client{cfg: c, base: u, http: &http.Client{Transport: tr, Jar: jar, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type response struct {
	Result  int
	Data    json.RawMessage
	ErrMsg  string
	Message string
}

func (c *Client) post(ctx context.Context, path string, body any) (response, error) {
	var r response
	p, e := json.Marshal(body)
	if e != nil {
		return r, e
	}
	target := *c.base
	target.Path = path
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(p))
	if e != nil {
		return r, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", strings.TrimSuffix(c.base.String(), "/")+"/")
	req.Header.Set("Origin", strings.TrimSuffix(c.base.String(), "/"))
	res, e := c.http.Do(req)
	if e != nil {
		return r, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return r, domain.RouterHTTP(res.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if e != nil {
		return r, e
	}
	if len(raw) > 2<<20 {
		return r, domain.ErrRouterResponse
	}
	if e = json.Unmarshal(raw, &r); e != nil {
		return r, fmt.Errorf("iKuai response: %w", e)
	}
	return r, nil
}
func (c *Client) login(ctx context.Context) error {
	digest := md5.Sum([]byte(c.cfg.Password))
	r, e := c.post(ctx, "/Action/login", map[string]string{"username": c.cfg.Username, "passwd": hex.EncodeToString(digest[:]), "pass": base64.StdEncoding.EncodeToString([]byte("salt_11" + c.cfg.Password)), "remember_password": "false"})
	if e != nil {
		return e
	}
	if r.Result != 10000 {
		return domain.RouterLogin(r.Result)
	}
	c.loggedIn = true
	return nil
}

// TestConnection verifies authentication without reading or changing DNAT rules.
func (c *Client) TestConnection(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireSession()
	return c.login(ctx)
}

func sessionExpired(result int) bool {
	return result == 10001 || result == 10002 || result == 10014
}

// The router can expire sess_key without clearing the HTTP cookie. Caller holds mu.
func (c *Client) expireSession() {
	c.loggedIn = false
	c.http.Jar, _ = cookiejar.New(nil)
}

func (c *Client) action(ctx context.Context, a string, p any) (json.RawMessage, error) {
	for attempt := 0; ; attempt++ {
		if !c.loggedIn {
			if err := c.login(ctx); err != nil {
				return nil, err
			}
		}
		r, err := c.post(ctx, "/Action/call", map[string]any{"func_name": "dnat", "action": a, "param": p})
		if errors.Is(err, domain.ErrRouterSession) || (err == nil && sessionExpired(r.Result)) {
			c.expireSession()
			// Replay only reads; mutations use their regular readback to check the outcome.
			if a == "show" && attempt == 0 {
				continue
			}
			return nil, domain.ErrRouterSession
		}
		if err != nil {
			return nil, err
		}
		if r.Result != 30000 {
			return nil, domain.RouterOperation(r.Result)
		}
		return r.Data, nil
	}
}
func (c *Client) List(ctx context.Context) ([]hyperv.Rule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.list(ctx)
}
func (c *Client) list(ctx context.Context) ([]hyperv.Rule, error) {
	list := []hyperv.Rule{}
	for offset := 0; offset < 10000; offset += 100 {
		data, e := c.action(ctx, "show", map[string]string{"TYPE": "total,data", "limit": fmt.Sprintf("%d,100", offset), "ORDER_BY": "id", "ORDER": "asc"})
		if e != nil {
			return nil, e
		}
		var rows struct {
			Data  []map[string]json.RawMessage
			Total json.RawMessage
		}
		if e = json.Unmarshal(data, &rows); e != nil {
			return nil, e
		}
		for _, row := range rows.Data {
			val := func(k string) string { return value(row[k]) }
			r := hyperv.Rule{ID: val("id"), Label: val("comment"), Interface: val("interface"), External: val("wan_port"), IP: val("lan_addr"), Internal: val("lan_port"), Protocol: val("protocol"), Enabled: val("enabled"), Source: val("src_addr")}
			if r.ID == "" {
				return nil, domain.ErrRouterRuleID
			}
			list = append(list, r)
		}
		total, e := strconv.Atoi(value(rows.Total))
		if e != nil || total < 0 || len(rows.Data) > 100 {
			return nil, domain.ErrRouterPagination
		}
		if offset+len(rows.Data) == total {
			return list, nil
		}
		if len(rows.Data) != 100 || offset+len(rows.Data) > total {
			return nil, domain.ErrRouterChanged
		}
	}
	return nil, domain.ErrRouterLimit
}
func value(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
func lookup(rows []hyperv.Rule, id, label string) (hyperv.Rule, error) {
	var found hyperv.Rule
	for _, m := range rows {
		if (id != "" && m.ID == id) || (label != "" && m.Label == label) {
			if found.ID != "" || m.Label != label || (id != "" && m.ID != id) {
				return found, domain.ErrRouterRuleChanged
			}
			found = m
		}
	}
	return found, nil
}
func (c *Client) read(ctx context.Context, id, label string) (hyperv.Rule, error) {
	r, e := c.list(ctx)
	if e != nil {
		return hyperv.Rule{}, e
	}
	return lookup(r, id, label)
}
func overlap(existing string, port int) bool {
	for _, v := range strings.Split(existing, ",") {
		p := strings.Split(strings.TrimSpace(v), "-")
		lo, e1 := strconv.Atoi(strings.TrimSpace(p[0]))
		hi, e2 := strconv.Atoi(strings.TrimSpace(p[len(p)-1]))
		if (e1 != nil || e2 != nil || len(p) > 2 || lo <= 0 || hi > 65535 || lo > hi) || (port >= lo && port <= hi) {
			return true
		}
	}
	return false
}
func (c *Client) Create(ctx context.Context, w hyperv.Rule) (hyperv.Rule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, e := c.list(ctx)
	if e != nil {
		return w, e
	}
	port, e := strconv.Atoi(w.External)
	if e != nil {
		return w, e
	}
	for _, r := range rows {
		if r.Label == w.Label {
			return w, domain.ErrMappingExists
		}
	}
	for _, r := range rows {
		if overlap(r.External, port) {
			return w, domain.ErrMappingConflict
		}
	}
	_, writeErr := c.action(ctx, "add", w)
	rows, readErr := c.list(ctx)
	if readErr != nil {
		return w, errors.Join(domain.ErrMappingUnconfirmed, writeErr, readErr)
	}
	actual, err := lookup(rows, "", w.Label)
	if err != nil || actual.ID == "" {
		return actual, errors.Join(domain.ErrMappingUnconfirmed, writeErr, err, domain.ErrRouterReadback)
	}
	w.ID = actual.ID
	if w != actual {
		return actual, errors.Join(domain.ErrMappingUnconfirmed, domain.ErrRouterReadback)
	}
	for _, r := range rows {
		if r.ID != actual.ID && overlap(r.External, port) {
			return actual, errors.Join(domain.ErrMappingUnconfirmed, domain.PortOccupied(r.ID))
		}
	}
	return actual, nil
}
func (c *Client) Replace(ctx context.Context, old, want hyperv.Rule) (hyperv.Rule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, e := c.read(ctx, old.ID, old.Label)
	if e != nil {
		return a, e
	}
	if a != old || old.ID == "" || want.ID != old.ID || want.Label != old.Label {
		return a, domain.ErrRouterRuleChanged
	}
	_, writeErr := c.action(ctx, "edit", want)
	a, readErr := c.read(ctx, old.ID, old.Label)
	if readErr == nil && a == want {
		return a, nil
	}
	if writeErr != nil || readErr != nil {
		return a, errors.Join(writeErr, readErr)
	}
	return a, domain.ErrRouterReadback
}
func (c *Client) Delete(ctx context.Context, old hyperv.Rule) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, e := c.read(ctx, old.ID, old.Label)
	if e != nil {
		return e
	}
	if old.ID == "" || a != old {
		return domain.ErrRouterRuleChanged
	}
	_, writeErr := c.action(ctx, "del", map[string]string{"id": old.ID})
	a, readErr := c.read(ctx, old.ID, old.Label)
	if readErr == nil && a.ID == "" {
		return nil
	}
	if writeErr != nil || readErr != nil {
		return errors.Join(writeErr, readErr)
	}
	return domain.ErrRouterDelete
}
