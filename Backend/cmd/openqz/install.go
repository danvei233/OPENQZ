package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"openqz/internal/master"
	"openqz/internal/store"
)

//go:embed install.html
var installPage []byte

type installConfig struct {
	DBDriver   string `json:"dbDriver"`
	DBDSN      string `json:"dbDSN"`
	StorageKey string `json:"storageKey"`
	PublicURL  string `json:"publicURL"`
}
type installer struct {
	path, token string
	mu          sync.Mutex
	done        chan struct{}
}

func loadInstall(path string) (installConfig, error) {
	var c installConfig
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	if json.Unmarshal(b, &c) != nil || c.DBDriver == "" || c.DBDSN == "" || c.PublicURL == "" || c.StorageKey == "" {
		return c, fmt.Errorf("安装配置 %s 缺失字段或格式错误，请恢复备份", path)
	}
	return c, nil
}
func bootConfig(mode deploymentMode) (installConfig, bool, error) {
	path := envOr("OPENQZ_CONFIG", "./openqz.json")
	// Existing deployments use the complete environment, never mix keys across stores.
	if os.Getenv("OPENQZ_STORAGE_KEY") != "" {
		return installConfig{envOr("OPENQZ_DB_DRIVER", "sqlite"), envOr("OPENQZ_DB_DSN", "./openqz.db"), os.Getenv("OPENQZ_STORAGE_KEY"), strings.TrimSpace(os.Getenv("OPENQZ_PUBLIC_URL"))}, true, nil
	}
	c, err := loadInstall(path)
	if !os.IsNotExist(err) {
		return c, false, err
	}
	if mode.readOnly || os.Getenv("OPENQZ_DB_DSN") != "" || os.Getenv("OPENQZ_ADMIN_PASSWORD") != "" {
		return c, false, errors.New("已有环境部署缺少 OPENQZ_STORAGE_KEY，请恢复原密钥")
	}
	if _, e := os.Stat(path + ".pending"); !os.IsNotExist(e) {
		return c, false, fmt.Errorf("检测到中断的安装 %s.pending，请核对数据库和配置后恢复", path)
	}
	if err := serveInstall(path); err != nil {
		return c, false, err
	}
	c, err = loadInstall(path)
	return c, false, err
}
func serveInstall(path string) error {
	h := &installer{path: path, token: rand.Text(), done: make(chan struct{})}
	addr := envOr("OPENQZ_ADDR", "127.0.0.1:8080")
	fmt.Fprintf(os.Stderr, "OpenQZ 首次启动：http://%s/install  一次性安装码：%s\n", addr, h.token)
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 15 * time.Second}
	fail := make(chan error, 1)
	go func() { fail <- srv.ListenAndServe() }()
	select {
	case err := <-fail:
		return err
	case <-h.done:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
func (h *installer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	if r.URL.Path == "/" && r.Method == "GET" {
		http.Redirect(w, r, "/install", 302)
		return
	}
	if r.URL.Path != "/install" {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(installPage)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "仅支持 GET 和 POST", 405)
		return
	}
	var in struct{ Token, PublicURL, DBDriver, DBDSN, Username, Password string }
	if strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in) != nil {
		http.Error(w, "安装参数格式有误", 400)
		return
	}
	if h.token == "" || subtle.ConstantTimeCompare([]byte(h.token), []byte(in.Token)) != 1 {
		http.Error(w, "安装码有误，请查看当前服务的启动输出。", 403)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, e := os.Stat(h.path); !os.IsNotExist(e) {
		http.Error(w, "已安装或配置文件无法访问。", 409)
		return
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`).MatchString(in.Username) || len(in.Password) < 12 || len(in.Password) > 72 {
		http.Error(w, "账号应以字母或数字开头，仅含字母、数字、点、下划线和连字符。密码长度为 12–72 字节。", 400)
		return
	}
	u, e := url.Parse(strings.TrimSpace(in.PublicURL))
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		http.Error(w, "请填写主控 HTTPS 根地址，如 https://panel.example.com；本机调试可用 http://127.0.0.1:8080。", 400)
		return
	}
	c := installConfig{DBDriver: in.DBDriver, PublicURL: u.Scheme + "://" + u.Host, DBDSN: strings.TrimSpace(in.DBDSN)}
	switch c.DBDriver {
	case "sqlite":
		c.DBDSN, e = filepath.Abs(filepath.Join(filepath.Dir(h.path), "openqz.db"))
		if e != nil {
			http.Error(w, "请检查配置文件目录。", 400)
			return
		}
		if _, e = os.Stat(c.DBDSN); !os.IsNotExist(e) {
			http.Error(w, "openqz.db 已存在或无法访问，请核对原配置及密钥。", 409)
			return
		}
	case "mysql":
		v, err := mysql.ParseDSN(c.DBDSN)
		if err != nil || v.DBName == "" || v.Net != "tcp" || v.AllowAllFiles || v.MultiStatements {
			http.Error(w, "请填写有效的 MySQL TCP 连接串和数据库名。", 400)
			return
		}
		v.ParseTime = true
		v.Timeout = 6 * time.Second
		c.DBDSN = v.FormatDSN()
	case "postgres":
		v, err := url.Parse(c.DBDSN)
		if err != nil || (v.Scheme != "postgres" && v.Scheme != "postgresql") || v.Hostname() == "" || len(v.Path) < 2 {
			http.Error(w, "请填写包含主机和库名的 PostgreSQL 连接 URL。", 400)
			return
		}
		q := v.Query()
		q.Set("connect_timeout", "6")
		v.RawQuery = q.Encode()
		c.DBDSN = v.String()
	default:
		http.Error(w, "请选择支持的数据库。", 400)
		return
	}
	key := make([]byte, 32)
	rand.Read(key)
	c.StorageKey = base64.StdEncoding.EncodeToString(key)
	pending := h.path + ".pending"
	f, err := os.OpenFile(pending, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		http.Error(w, "无法创建安装配置，请检查目录权限和 .pending 文件。", 409)
		return
	}
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	if e = f.Close(); err != nil || e != nil {
		os.Remove(pending)
		http.Error(w, "保存失败，请检查磁盘空间和目录权限。", 500)
		return
	}
	if err = store.CheckEmptyDatabase(c.DBDriver, c.DBDSN, key); err != nil {
		os.Remove(pending)
		if errors.Is(err, store.ErrDatabaseInUse) {
			http.Error(w, err.Error(), 409)
			return
		}
		http.Error(w, "连接数据库失败，请检查地址、库名、账号密码、TLS 和访问权限。", 400)
		return
	}
	if err = initializeDatabase(c, key, in.Username, in.Password); err != nil {
		http.Error(w, "初始化失败："+err.Error()+"。已保留 .pending 配置，请按安装手册恢复。", 500)
		return
	}
	if os.Rename(pending, h.path) != nil {
		http.Error(w, "数据库已初始化，请将 .pending 配置恢复为正式文件再启动。", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"installed":true}`)
	close(h.done)
}
func initializeDatabase(c installConfig, key []byte, user, password string) error {
	db, err := store.Open(c.DBDriver, c.DBDSN, key)
	if err != nil {
		return errors.New("创建主控表失败，请检查建表和索引权限")
	}
	defer db.Close()
	if _, err = db.HostControl(); err != nil {
		return errors.New("创建被控接入表失败")
	}
	if err = db.EnsureProvisioningTemplate(context.Background()); err != nil {
		return errors.New("写入默认套餐失败")
	}
	if err = master.New(db, nil).Bootstrap(context.Background(), user, password); err != nil {
		return errors.New("创建管理员失败")
	}
	return nil
}
