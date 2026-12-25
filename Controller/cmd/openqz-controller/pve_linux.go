//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/hostcontrol"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/hypervpanel"
	"openqz/controller/internal/ikuai"
	"openqz/controller/internal/panel"
	"openqz/controller/internal/pve"
	"openqz/controller/internal/storage"
	"openqz/controller/panelweb"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
	hostwire "openqz/host-protocol"
)

func checkPVE(path string) error { _, err := pve.Load(path); return err }
func runPVE(parent context.Context, dir, cfg, guestPath string, log func(error), restart chan<- struct{}) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	lock, err := os.OpenFile(filepath.Join(dir, "pve.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return domain.ErrPVELocked
	}
	client, id, err := hostcontrol.Load(filepath.Join(dir, "identity.json"))
	if err != nil {
		return err
	}
	key := sha256.Sum256([]byte(id.Master))
	state := filepath.Join(dir, fmt.Sprintf("pve-%x-%d-%d", key[:8], id.HostID, id.Epoch))
	if err = os.MkdirAll(state, 0700); err != nil {
		return err
	}
	c, err := pve.Load(cfg)
	if err != nil {
		return err
	}
	hostname, err := os.Hostname()
	if err != nil || hostname != c.Node {
		return domain.ErrPVEConfig
	}
	db, err := storage.Open(filepath.Join(state, "pve.sqlite"))
	if err != nil {
		return err
	}
	defer db.Close()
	driver, conf, err := pve.NewWithLedger(ctx, c, host.ID(id.HostID), pve.Local, db.DB())
	if err != nil {
		return err
	}
	if err = driver.Attach(ctx, db.DB()); err != nil {
		return err
	}
	ledger, err := hyperv.OpenLedger(db.DB(), conf)
	if err != nil {
		return err
	}
	if err = ledger.RecoverInterrupted(ctx); err != nil {
		return err
	}
	if err = driver.RestoreBridgeFirewall(ctx, ledger); err != nil {
		return err
	}
	s := &hyperv.Service{Platform: driver, Config: conf, Ledger: ledger, NetworkPolicyPath: filepath.Join(state, "network-settings.json")}
	if raw, e := os.ReadFile(s.NetworkPolicyPath); e == nil {
		var list []hyperv.HostNetwork
		if err = json.Unmarshal(raw, &list); err != nil {
			return err
		}
		if err = s.SetNetworkPolicies(list, nil); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if c.Forwarding != nil {
		var router ikuai.Config
		for _, name := range []string{"ikuai-settings.json", "ikuai-password"} {
			path := filepath.Join(dir, name)
			if err := hostcontrol.CheckFile(path); err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if name == "ikuai-password" {
				router.Password = strings.TrimRight(string(data), "\r\n")
			} else if json.Unmarshal(data, &router) != nil {
				return domain.ErrRouterConfig
			}
		}
		s.Router, err = ikuai.New(router)
		if err != nil {
			return err
		}
	}
	manager, store, err := bootstrap.Open(filepath.Join(state, "runtime"))
	if err != nil {
		return err
	}
	defer store.Close()
	defer manager.Close()
	diagnostics := manager.Log.Diagnostics()
	defer routeDiagnostics(diagnostics)()
	log = func(e error) { fmt.Fprintln(diagnostics, e) }
	manager.Restore()
	if guestPath != "" {
		guest, done, err := hyperv.StartNativeGuest(ctx, conf, guestPath, ledger)
		if err != nil {
			return err
		}
		s.Guest = guest
		if rescue := guest.Rescue(ctx); rescue != nil {
			s.Rescue = rescue
		}
		detach, err := manager.AttachGuestService(guest.GuestService())
		if err != nil {
			return err
		}
		defer detach()
		go func() {
			err := <-done
			if ctx.Err() == nil {
				log(errors.Join(domain.ErrPVEGuest, err))
				cancel()
			}
		}()
	}
	if err = hypervpanel.RegisterPVE(manager, s, cfg, dir); err != nil {
		return err
	}
	updates := startControllerUpdates(ctx, id, store, restart, log)
	panelServer := &panel.Server{Manager: manager, Gate: panel.NewGate("", ""), Shutdown: func() {}, Updater: updates, HostID: id.HostID}
	panelServer.RouterUI = http.HandlerFunc(s.RouterUI)
	panelServer.PVEUI = pve.NewWebProxy()
	server := panelServer.TrustedEngine(panelweb.Assets())
	bridge := &panel.Bridge{}
	remote := client.Remote(ctx, state, s.DialRemote)
	dispatcher := hostcontrol.NewDispatcher(ctx, func(ctx context.Context, op hostwire.Operation) (json.RawMessage, error) {
		if op.Action == "console.tunnel" {
			return remote.Execute(op.Params)
		}
		if op.Action == "panel.request" {
			return bridge.Serve(ctx, server, op.Params)
		}
		return s.Execute(ctx, hyperv.Request{Action: op.Action, InstanceID: host.ID(op.InstanceID), TaskID: host.ID(op.TaskID), LookupTask: host.ID(op.LookupTaskID), Params: op.Params})
	})
	defer dispatcher.Close()
	defer cancel()
	go s.WarmPanel(ctx)
	go s.RunFailover(ctx, log)
	err = client.Run(ctx, id, managedCollector(s, updates, server, log), log, dispatcher)
	if ctx.Err() != nil && parent.Err() == nil {
		return domain.ErrPVEGuest
	}
	return err
}
