package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/host-protocol/rotatelog"
	"openqz/internal/hostcontrol"
	"openqz/internal/httpapi"
	"openqz/internal/lightboat"
	"openqz/internal/managednode"
	"openqz/internal/master"
	"openqz/internal/qz"
	"openqz/internal/store"
	"openqz/internal/updater"
)

var version = "dev"
var errRestart = errors.New("update worker restart")

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if handled, err := updater.Supervise(version); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	logs, err := rotatelog.Open(envOr("OPENQZ_LOG_DIR", "./logs"), "openqz.log")
	if err != nil {
		log.Fatal("初始化运行日志：", err)
	}
	writer := logs.Writer("openqz.log")
	gin.DefaultWriter, gin.DefaultErrorWriter = writer, writer
	log.SetOutput(writer)
	if err := run(); err != nil {
		if errors.Is(err, errRestart) {
			os.Exit(updater.RestartCode)
		}
		log.Print(err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	mode, err := readDeploymentMode()
	if err != nil {
		return err
	}
	cfg, fromEnv, err := bootConfig(mode)
	if err != nil {
		return err
	}
	storageKey, err := readStorageKey(cfg.StorageKey)
	if err != nil {
		return err
	}
	adminUser := strings.TrimSpace(os.Getenv("OPENQZ_ADMIN_USER"))
	adminPassword := os.Getenv("OPENQZ_ADMIN_PASSWORD")
	callbackURL := cfg.PublicURL
	if fromEnv && (adminUser == "" || adminPassword == "") {
		return errors.New("OPENQZ_ADMIN_USER and OPENQZ_ADMIN_PASSWORD are required")
	}
	if callbackURL == "" {
		return errors.New("OPENQZ_PUBLIC_URL is required and must be reachable by QZ nodes")
	}

	if !fromEnv && cfg.DBDriver == "sqlite" {
		if _, err := os.Stat(cfg.DBDSN); err != nil {
			return errors.New("已安装的主控数据库无法访问，请恢复原数据库")
		}
	}
	repository, err := store.Open(cfg.DBDriver, cfg.DBDSN, storageKey)
	if err != nil {
		return fmt.Errorf("打开 %s 数据库失败，请检查连接配置、表结构和权限", cfg.DBDriver)
	}
	defer repository.Close()

	config := httpapi.Config{
		SiteImageDir:          envOr("OPENQZ_SITE_IMAGE_DIR", "./uploads/site"),
		VNCGatewayURL:         strings.TrimSpace(os.Getenv("OPENQZ_VNC_GATEWAY_URL")),
		VNCGatewaySecret:      os.Getenv("OPENQZ_VNC_GATEWAY_SECRET"),
		VNCRelayListenAddress: strings.TrimSpace(os.Getenv("OPENQZ_VNC_RELAY_LISTEN")),
		VNCRelayAdvertiseHost: strings.TrimSpace(os.Getenv("OPENQZ_VNC_RELAY_HOST")),
	}
	hostControlEnabled, err := strconv.ParseBool(envOr("OPENQZ_ENABLE_HOST_CONTROL", strconv.FormatBool(!fromEnv)))
	if err != nil {
		return errors.New("OPENQZ_ENABLE_HOST_CONTROL must be a boolean")
	}
	if hostControlEnabled && !mode.readOnly {
		hostRepo, err := repository.HostControl()
		if err != nil {
			return fmt.Errorf("initialize controller records: %w", err)
		}
		config.HostControl, err = hostcontrol.New(hostRepo, storageKey, nil)
		if err != nil {
			return err
		}
		config.HostHub = hostcontrol.NewHub(config.HostControl, hostRepo)
		config.Certificates = hostcontrol.NewCertificates(os.Getenv("OPENQZ_REMOTE_CONFIG"), config.HostHub)
		defer config.HostHub.Close()
	}
	var client master.NodeClient = qz.New(callbackURL)
	var managedClient *managednode.Client
	if config.HostHub != nil {
		managedClient = &managednode.Client{Client: qz.New(callbackURL), Hub: config.HostHub, History: repository}
		client = managedClient
	}
	service := master.New(repository, client)
	service.ExpiryGuard = master.ExpiryGuard{Disabled: !mode.expiryEnabled(), BlockDelete: mode.blockDelete, ArmOnSave: mode.armExpiryOnSave}
	if !mode.readOnly {
		key := os.Getenv("OPENQZ_LIGHTBOAT_API_KEY")
		if key != "" && !lightboat.ValidKey(key) {
			log.Print("已忽略无效的 OPENQZ_LIGHTBOAT_API_KEY：至少 24 字节且首尾须无空格")
		}
		var hosts lightboat.Hosts
		var placement lightboat.Placement
		if managedClient != nil {
			hosts, placement = config.HostControl, managedClient
		}
		config.Lightboat, err = lightboat.New(context.Background(), service, repository, hosts, placement)
		if err != nil {
			log.Printf("小黑财务接口已关闭：%v", err)
		} else {
			config.LightboatKey = key
		}
	}
	config.Updater, err = updater.New(version, repository)
	if err != nil {
		log.Print("系统更新服务不可用：", err)
	}
	handler := mode.guard(httpapi.New(service, config))
	siteDir := strings.TrimSpace(os.Getenv("OPENQZ_STATIC_DIR"))
	if !fromEnv && siteDir == "" {
		if _, e := os.Stat("./web"); e == nil {
			siteDir = "./web"
		}
	}
	if siteDir != "" || bundledWeb != nil {
		site, closeSite, err := openStaticSite(siteDir, handler)
		if err != nil {
			return fmt.Errorf("open static site: %w", err)
		}
		defer closeSite()
		handler = site
	}
	if fromEnv {
		if err := service.Bootstrap(context.Background(), adminUser, adminPassword); err != nil {
			return fmt.Errorf("initialize admin account: %w", err)
		}
	} else if ok, err := repository.HasAnyAdmin(context.Background()); err != nil || !ok {
		return errors.New("当前数据库缺少管理员，请核对安装配置和数据库备份")
	}
	if !mode.readOnly {
		if err := repository.EnsureProvisioningTemplate(context.Background()); err != nil {
			return fmt.Errorf("initialize provisioning template: %w", err)
		}
	}

	runtimeCtx, stopRuntime := context.WithCancel(context.Background())
	defer stopRuntime()
	var restart <-chan struct{}
	if config.Updater != nil && !mode.readOnly {
		config.Updater.Start(runtimeCtx)
		restart = config.Updater.Restart()
	}
	if config.HostHub != nil {
		go config.Certificates.Run(runtimeCtx)
		probeDone := make(chan struct{})
		go func() {
			defer close(probeDone)
			config.HostHub.Probe(runtimeCtx, func(err error) { log.Print("在线统计：", err) })
		}()
		samplerDone := make(chan struct{})
		go func() {
			defer close(samplerDone)
			managedClient.RunMonitorSampler(runtimeCtx, func(err error) { log.Print("monitor sampler: ", err) })
		}()
		done := make(chan struct{})
		go func() {
			defer close(done)
			config.HostHub.Run(runtimeCtx, func(err error) { log.Print("host controller task: ", err) })
		}()
		defer func() {
			stopRuntime()
			config.HostHub.Close()
			<-done
			<-samplerDone
			<-probeDone
		}()
	}
	if mode.expiryEnabled() {
		go runExpiryScheduler(runtimeCtx, service)
	} else {
		log.Print("OpenQZ expiry scheduler disabled")
	}
	if mode.readOnly {
		log.Print("OpenQZ staging read-only mode enabled")
	} else {
		go runPowerReconciler(runtimeCtx, service)
		go runManagedProvisionReconciler(runtimeCtx, service)
	}

	server := &http.Server{
		Addr:              envOr("OPENQZ_ADDR", "127.0.0.1:8080"),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	go func() {
		log.Printf("OpenQZ API listening on %s", server.Addr)
		serverErrors <- server.Serve(listener)
	}()
	if config.Updater != nil && !mode.readOnly {
		go checkWorker(runtimeCtx, listener.Addr().(*net.TCPAddr), config.Updater)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)
	var result error
	select {
	case err := <-serverErrors:
		stopRuntime()
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve OpenQZ API: %w", err)
		}
		return nil
	case <-restart:
		result = errRestart
	case <-updater.ParentStopped():
	case <-stop:
	}
	stopRuntime()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		return fmt.Errorf("stop OpenQZ API: %w", err)
	}
	return result
}

func checkWorker(ctx context.Context, addr *net.TCPAddr, m *updater.Manager) {
	if !m.AwaitingHealth() {
		return
	}
	host := addr.IP.String()
	if addr.IP.IsUnspecified() {
		host = "127.0.0.1"
		if addr.IP.To4() == nil {
			host = "::1"
		}
	}
	target := "http://" + net.JoinHostPort(host, strconv.Itoa(addr.Port)) + "/api/v1/site"
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return
		}
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				m.Ready()
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func runManagedProvisionReconciler(ctx context.Context, service *master.Service) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.ReconcileManagedProvisions(ctx); err != nil && ctx.Err() == nil {
				log.Print("reconcile managed provisioning: ", err)
			}
		}
	}
}

func runPowerReconciler(ctx context.Context, service *master.Service) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.ReconcileShutdowns(ctx); err != nil && ctx.Err() == nil {
				log.Print("reconcile QZ shutdown tasks: ", err)
			}
		}
	}
}

func runExpiryScheduler(ctx context.Context, service *master.Service) {
	run := func() {
		if err := service.ProcessExpiry(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("process expiry policies: %v", err)
		}
	}
	run()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func readStorageKey(value string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err == nil && len(key) == 32 {
		return key, nil
	}
	if len(value) == 32 {
		return []byte(value), nil
	}
	return nil, errors.New("OPENQZ_STORAGE_KEY must contain 32 random bytes, encoded as base64")
}

func envOr(name, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}
