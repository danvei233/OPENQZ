package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kardianos/service"
	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/hostcontrol"
	"openqz/controller/internal/hostpipe"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/hypervpanel"
	"openqz/controller/internal/panel"
	"openqz/controller/panelweb"
	host "openqz/controller/sdk/host/v1"
	hostwire "openqz/host-protocol"
	"openqz/update/updater"
)

type managedProgram struct {
	cancel  context.CancelFunc
	done    chan error
	run     func(context.Context, func(error)) error
	prepare func() error
	mu      sync.Mutex
}

func (p *managedProgram) Start(s service.Service) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.prepare(); err != nil {
		return err
	}
	logger, err := s.Logger(nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan error, 1)
	go func() {
		err := p.run(ctx, func(e error) { _ = logger.Error(e) })
		if err != nil {
			_ = logger.Error(err)
		}
		p.done <- err
		if ctx.Err() == nil {
			// Stop the SCM service when the binding is revoked or setup fails.
			// Report the exit first because Stop waits for this goroutine.
			_ = s.Stop()
		}
	}()
	return nil
}

func (p *managedProgram) Stop(service.Service) error {
	p.mu.Lock()
	cancel, done := p.cancel, p.done
	p.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-time.After(30 * time.Second):
		return errors.New("host controller service did not stop within 30 seconds")
	}
}

func runManaged(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := flag.NewFlagSet("managed", flag.ContinueOnError)
	f.SetOutput(stderr)
	home := f.String("home", "", "existing access-restricted state directory")
	config := f.String("config", "", "Hyper-V config file")
	platform := f.String("platform", "hyperv", "hyperv or pve")
	origin := f.String("master", "", "HTTPS master origin for pairing")
	guestConfig := f.String("guest-config", "", "validated GuestService configuration")
	rescueConfig := f.String("rescue-config", "", "validated native rescue configuration")
	routerURL := f.String("ikuai-url", "", "iKuai HTTP or HTTPS origin")
	routerUser := f.String("ikuai-user", "", "iKuai service account")
	routerPin := f.String("ikuai-pin", "", "pinned iKuai certificate SHA-256")
	routerSecret := f.String("ikuai-secret-file", "", "protected file containing iKuai password")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *home == "" || f.NArg() != 1 {
		return errors.New("managed requires -home and one command: pair, change-master, unbind, run, install, start, stop, restart, status or uninstall")
	}
	dir, err := filepath.Abs(*home)
	if err != nil {
		return err
	}
	if err := hostcontrol.CheckDirectory(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "identity.json")
	if *platform != "hyperv" && *platform != "pve" {
		return errors.New("请选择 hyperv 或 pve 平台")
	}
	action := f.Arg(0)
	if action == "pair" {
		client, err := hostcontrol.New(*origin)
		if err != nil {
			return err
		}
		name, err := os.Hostname()
		if err != nil {
			return err
		}
		driver := *platform
		if driver == "pve" {
			driver = "kvm"
			name = "PVE · " + name
		}
		b, err := client.Pair(ctx, path, name, driver, func(p hostwire.Pairing) {
			fmt.Fprintf(out, "配对码：%s（5 分钟内有效）\n", p.Code)
		})
		if err == nil {
			fmt.Fprintf(out, "已绑定宿主机 %d\n", b.HostID)
		}
		return err
	}
	if action == "unbind" {
		return hostcontrol.RemoveIdentity(path)
	}
	if action == "change-master" {
		return hostcontrol.ChangeOrigin(ctx, path, *origin)
	}
	if *config == "" {
		return errors.New("managed service requires -config")
	}
	cfg, err := filepath.Abs(*config)
	if err != nil {
		return err
	}
	check := func() error {
		_, _, err := hostcontrol.Load(path)
		if err != nil {
			return err
		}
		if err := hostcontrol.CheckFile(cfg); err != nil {
			return err
		}
		if err := hostcontrol.CheckDirectory(filepath.Dir(cfg)); err != nil {
			return err
		}
		for _, file := range []string{*guestConfig, *rescueConfig, *routerSecret} {
			if file == "" {
				continue
			}
			if err := hostcontrol.CheckFile(file); err != nil {
				return err
			}
			if err := hostcontrol.CheckDirectory(filepath.Dir(file)); err != nil {
				return err
			}
		}
		if *platform == "pve" {
			return checkPVE(cfg)
		}
		_, err = hyperv.LoadConfig(cfg)
		return err
	}
	runPlatform := func(ctx context.Context, log func(error), restart chan<- struct{}) error {
		if *platform == "pve" {
			return runPVE(ctx, dir, cfg, *guestConfig, log, restart)
		}
		lock, err := hyperv.ExclusiveRunner(dir)
		if err != nil {
			return err
		}
		defer lock.Close()
		client, identity, err := hostcontrol.Load(path)
		if err != nil {
			return err
		}
		masterDigest := sha256.Sum256([]byte(identity.Master))
		state := filepath.Join(dir, fmt.Sprintf("host-%s-%d-%d", hex.EncodeToString(masterDigest[:8]), identity.HostID, identity.Epoch))
		options := hypervRunOptions{
			home: state, config: cfg, guestConfig: *guestConfig, rescueConfig: *rescueConfig,
			routerURL: *routerURL, routerUser: *routerUser, routerPin: *routerPin, routerSecret: *routerSecret,
			routerSettingsPath: filepath.Join(dir, "ikuai-settings.json"), routerPasswordPath: filepath.Join(dir, "ikuai-password"),
			hostID: host.ID(identity.HostID),
		}
		manager, store, err := bootstrap.Open(filepath.Join(state, "runtime"))
		if err != nil {
			return err
		}
		defer store.Close()
		defer manager.Close()
		diagnostics := manager.Log.Diagnostics()
		defer routeDiagnostics(diagnostics)()
		err = withHyperV(ctx, options, "stream", diagnostics, func(ctx context.Context, s *hyperv.Service) error {
			manager.Restore()
			if guest, ok := s.Guest.(hyperv.NativeGuest); ok {
				detach, err := manager.AttachGuestService(guest.GuestService())
				if err != nil {
					return err
				}
				defer detach()
			}
			if err := hypervpanel.RegisterManaged(manager, s, cfg, filepath.Join(dir, "ikuai-settings.json"), filepath.Join(dir, "ikuai-password")); err != nil {
				return err
			}
			updates := startControllerUpdates(ctx, identity, store, restart, log)
			panelServer := (&panel.Server{RouterUI: http.HandlerFunc(s.RouterUI), Manager: manager, Gate: panel.NewGate("", ""), Shutdown: func() {},
				Updater: updates, HostID: identity.HostID}).TrustedEngine(panelweb.Assets())
			if action == "service" {
				closePipe, err := hostpipe.Serve(panelServer, log, updater.IsWorker())
				if err != nil {
					return err
				}
				defer closePipe()
			}
			panelBridge := &panel.Bridge{}
			consoleTunnels := hostcontrol.NewConsoleTunnels()
			defer consoleTunnels.Close()
			remote := client.Remote(ctx, state, s.DialRemote)
			dispatcher := hostcontrol.NewDispatcher(ctx, func(ctx context.Context, op hostwire.Operation) (json.RawMessage, error) {
				if op.Action == "panel.request" {
					return panelBridge.Serve(ctx, panelServer, op.Params)
				}
				if op.Action == "console.tunnel" {
					var req hostwire.RemoteRequest
					if json.Unmarshal(op.Params, &req) == nil && (req.Operation == "relay" || strings.HasPrefix(req.Operation, "remote")) {
						return remote.Execute(op.Params)
					}
					return consoleTunnels.Execute(ctx, op.Params)
				}
				return s.Execute(ctx, hyperv.Request{
					Action: op.Action, InstanceID: host.ID(op.InstanceID), TaskID: host.ID(op.TaskID),
					LookupTask: host.ID(op.LookupTaskID), Params: op.Params,
				})
			})
			defer dispatcher.Close()
			warmCtx, stopWarm := context.WithCancel(ctx)
			defer stopWarm()
			go s.WarmPanel(warmCtx)
			return client.Run(ctx, identity, managedCollector(s, updates, panelServer, log), func(e error) { fmt.Fprintln(diagnostics, e) }, dispatcher)
		})
		if action == "service" && errors.Is(err, hostcontrol.ErrRevoked) {
			// Keep the guest keys, ledgers and VMs. Never clear a replacement
			// identity if the administrator changed it while this runner was up.
			if _, current, loadErr := hostcontrol.Load(path); loadErr == nil && current.Binding == identity.Binding {
				err = errors.Join(err, hostpipe.ManualStart(), hostcontrol.RemoveIdentity(path))
			}
		}
		return err
	}
	run := func(ctx context.Context, log func(error)) error {
		if !updater.IsWorker() {
			if handled, err := superviseController(ctx, action == "service", log); handled {
				return err
			}
		}
		restart := make(chan struct{})
		return runUpdateWorker(ctx, updater.ParentStopped(), restart, func(life context.Context) error {
			return runPlatform(life, log, restart)
		})
	}
	// Only the supervisor registers with SCM. A worker inherits the same
	// command line, including "service", and runs the platform directly.
	if action == "run" || action == "service" && updater.IsWorker() {
		if err := check(); err != nil {
			return err
		}
		return run(ctx, func(e error) { fmt.Fprintln(stderr, e) })
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	p := &managedProgram{run: run, prepare: check}
	serviceArgs := []string{"managed", "-home", dir, "-config", cfg, "-platform", *platform}
	for _, entry := range [][2]string{
		{"-guest-config", *guestConfig}, {"-rescue-config", *rescueConfig},
		{"-ikuai-url", *routerURL}, {"-ikuai-user", *routerUser},
		{"-ikuai-pin", *routerPin}, {"-ikuai-secret-file", *routerSecret},
	} {
		if entry[1] != "" {
			value := entry[1]
			if entry[0] == "-guest-config" || entry[0] == "-rescue-config" || entry[0] == "-ikuai-secret-file" {
				value, err = filepath.Abs(value)
				if err != nil {
					return err
				}
			}
			serviceArgs = append(serviceArgs, entry[0], value)
		}
	}
	serviceArgs = append(serviceArgs, "service")
	svc, err := service.New(p, &service.Config{
		Name: "openqz-host-controller", DisplayName: "OpenQZ Host Controller",
		Description: "OpenQZ Hyper-V management, GuestService and pairing service.",
		Executable:  self, Arguments: serviceArgs,
		Option: service.KeyValue{"OnFailure": "restart"},
	})
	if err != nil {
		return err
	}
	switch action {
	case "service":
		return svc.Run()
	case "status":
		status, er := svc.Status()
		if er != nil {
			return er
		}
		label := map[service.Status]string{service.StatusRunning: "running", service.StatusStopped: "stopped"}
		if _, err = fmt.Fprintln(out, label[status]); err != nil {
			return err
		}
		return nil
	case "install":
		if err := check(); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			if err := hostcontrol.CheckDirectory(filepath.Dir(self)); err != nil {
				return err
			}
			if err := hostcontrol.CheckFile(self); err != nil {
				return err
			}
		}
		return service.Control(svc, action)
	case "start", "stop", "restart", "uninstall":
		return service.Control(svc, action)
	default:
		return fmt.Errorf("unknown managed action %q", action)
	}
}

func collectHyperV(ctx context.Context, s *hyperv.Service) hostwire.Sample {
	v := hostwire.Sample{At: time.Now().UTC()}
	// Keep local paths, VM GUIDs and MAC addresses on the host. The master
	// needs probe data and the VM business IDs for the overview.
	v.Host, v.HostError = s.HostProbe(ctx)
	v.Instances, v.VMsError = s.InstanceStates(ctx)
	return v
}
