package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/term"
)

type object = map[string]any
type config struct {
	API      string `toml:"api"`
	Account  string `toml:"account"`
	Password string `toml:"password"`
}
type client struct {
	config
	http                   *http.Client
	token, cache, instance string
}
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.message) }
func readConfig(file string) (config, error) {
	var c config
	if file == "" {
		file = os.Getenv("OQC_CONFIG")
	}
	explicit := file != ""
	if !explicit {
		dir, err := os.UserConfigDir()
		if err != nil {
			return c, err
		}
		file = filepath.Join(dir, "oqc", "config.toml")
	}
	b, err := os.ReadFile(file)
	if err == nil {
		if toml.Unmarshal(b, &c) != nil {
			return c, errors.New("config.toml 格式错误，请检查 api、account 和 password 字符串")
		}
	} else if explicit || !os.IsNotExist(err) {
		return c, err
	}
	for key, dest := range map[string]*string{"OQC_API": &c.API, "OQC_ACCOUNT": &c.Account, "OQC_PASSWORD": &c.Password} {
		if val, ok := os.LookupEnv(key); ok {
			*dest = val
		}
	}
	u, err := url.Parse(strings.TrimSpace(c.API))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return c, errors.New("请设置 OQC_API 为主控 HTTPS 地址，详见 oqc login --help")
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/api/v1/portal") + "/api/v1/portal"
	u.RawPath = ""
	c.API = u.String()
	c.Account = strings.TrimSpace(c.Account)
	if c.Account == "" {
		return c, errors.New("请设置 OQC_ACCOUNT 为实例面板账号")
	}
	return c, nil
}
func newClient(c config) *client {
	a := &client{config: c, http: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if dir, err := os.UserCacheDir(); err == nil {
		a.cache = filepath.Join(dir, "oqc", fmt.Sprintf("%x.session", sha256.Sum256([]byte(c.API+"\x00"+c.Account))))
	}
	return a
}
func (a *client) request(method, path string, body any) (any, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequest(method, a.API+path, &buf)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	res, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == 204 {
		return object{"ok": true}, nil
	}
	var data any
	dec := json.NewDecoder(io.LimitReader(res.Body, 16<<20))
	dec.UseNumber()
	err = dec.Decode(&data)
	if res.StatusCode/100 != 2 {
		msg := http.StatusText(res.StatusCode)
		m, _ := data.(object)
		for _, k := range []string{"message", "error"} {
			if v, ok := m[k].(string); ok && v != "" {
				msg = v
				break
			}
		}
		if code, ok := m["code"].(string); ok && code != "" {
			msg = "[" + code + "] " + msg
		}
		return nil, &apiError{res.StatusCode, msg}
	}
	if err != nil {
		return nil, fmt.Errorf("API 响应格式异常: %w", err)
	}
	return data, nil
}
func secret(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", fmt.Errorf("请通过环境变量设置%s", prompt)
	}
	fmt.Fprint(os.Stderr, prompt+": ")
	b, e := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), e
}
func (a *client) login() error {
	a.token = ""
	if a.Password == "" {
		p, e := secret("面板密码 OQC_PASSWORD")
		if e != nil {
			return e
		}
		a.Password = p
	}
	v, e := a.request("POST", "/login", object{"mode": "instance", "username": a.Account, "password": a.Password})
	if e != nil {
		return e
	}
	m, _ := v.(object)
	a.token, _ = m["token"].(string)
	if a.token == "" {
		return errors.New("登录响应缺少会话")
	}
	if a.cache != "" {
		dir := filepath.Dir(a.cache)
		if err := os.MkdirAll(dir, 0700); err == nil {
			if f, err := os.CreateTemp(dir, "session-"); err == nil {
				defer os.Remove(f.Name())
				_, err = f.WriteString(a.token)
				if f.Close() == nil && err == nil && os.Rename(f.Name(), a.cache) == nil {
					return nil
				}
			}
		}
	}
	fmt.Fprintln(os.Stderr, "会话仅在本次运行有效，用户缓存目录写入失败")
	return nil
}
func (a *client) connect(action string) (object, error) {
	if b, err := os.ReadFile(a.cache); err == nil {
		a.token = strings.TrimSpace(string(b))
	}
	if action == "logout" {
		if a.token != "" {
			_, err := a.request("POST", "/logout", nil)
			if err != nil && !unauthorized(err) {
				return nil, err
			}
			if err = os.Remove(a.cache); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
		return object{"loggedOut": true}, nil
	}
	cached := action != "login" && a.token != ""
	if !cached {
		if err := a.login(); err != nil {
			return nil, err
		}
	}
	data, err := a.request("GET", "/instances", nil)
	if cached && unauthorized(err) {
		if err = a.login(); err == nil {
			data, err = a.request("GET", "/instances", nil)
		}
	}
	if err != nil {
		return nil, err
	}
	rows, _ := data.([]any)
	if len(rows) != 1 {
		return nil, errors.New("面板会话须唯一对应一台实例")
	}
	row, _ := rows[0].(object)
	id := fmt.Sprint(row["id"])
	name, _ := row["name"].(string)
	if !validID(id) || !strings.EqualFold(name, a.Account) {
		return nil, errors.New("实例与面板账号不匹配，请重新执行 oqc login")
	}
	a.instance = "/instances/" + id
	return object{"id": row["id"], "name": name, "state": row["state"]}, nil
}
func unauthorized(err error) bool { var e *apiError; return errors.As(err, &e) && e.status == 401 }
func (a *client) call(method, path string, body any) (any, error) {
	return a.request(method, a.instance+path, body)
}
