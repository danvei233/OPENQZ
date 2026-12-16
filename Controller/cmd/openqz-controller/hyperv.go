package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"openqz/controller/internal/hostcontrol"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/ikuai"
	"openqz/controller/internal/storage"
	host "openqz/controller/sdk/host/v1"
)

func runHyperV(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) error {
	f := flag.NewFlagSet("hyperv", flag.ContinueOnError)
	f.SetOutput(stderr)
	home := f.String("home", "", "private Hyper-V state directory")
	config := f.String("config", "", "Hyper-V config file")
	guestConfig := f.String("guest-config", "", "validated GuestService configuration")
	rescueConfig := f.String("rescue-config", "", "validated native rescue configuration; stream only")
	interval := f.Duration("interval", 5*time.Second, "inventory polling interval")
	routerURL := f.String("ikuai-url", "", "iKuai HTTP or HTTPS origin")
	routerUser := f.String("ikuai-user", "", "iKuai service account")
	routerPin := f.String("ikuai-pin", "", "pinned iKuai certificate SHA-256 for a self-signed certificate")
	routerSecret := f.String("ikuai-secret-file", "", "protected file containing iKuai password")
	if e := f.Parse(args); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return nil
		}
		return e
	}
	if *home == "" || *config == "" || f.NArg() != 1 {
		return errors.New("hyperv requires -home, -config and one command: call, stream or watch")
	}
	mode := f.Arg(0)
	if mode != "call" && mode != "stream" && mode != "watch" {
		return errors.New("choose hyperv call, stream or watch")
	}
	return withHyperV(ctx, hypervRunOptions{
		home: *home, config: *config, guestConfig: *guestConfig, rescueConfig: *rescueConfig,
		routerURL: *routerURL, routerUser: *routerUser, routerPin: *routerPin, routerSecret: *routerSecret,
	}, mode, stderr, func(life context.Context, s *hyperv.Service) error {
		return openHyperVMode(life, s, mode, *interval, in, out)
	})
}

type hypervRunOptions struct {
	home, config, guestConfig, rescueConfig        string
	routerURL, routerUser, routerPin, routerSecret string
	routerSettingsPath, routerPasswordPath         string
	hostID                                         host.ID
}

func withHyperV(ctx context.Context, o hypervRunOptions, mode string, stderr io.Writer, run func(context.Context, *hyperv.Service) error) error {
	home, config, guestConfig, rescueConfig := &o.home, &o.config, &o.guestConfig, &o.rescueConfig
	routerURL, routerUser, routerPin, routerSecret := &o.routerURL, &o.routerUser, &o.routerPin, &o.routerSecret
	routerSettingsPath, routerPasswordPath := &o.routerSettingsPath, &o.routerPasswordPath
	c, e := hyperv.LoadConfig(*config)
	if e != nil {
		return e
	}
	if o.hostID > 0 {
		c.HostID = o.hostID
	}
	if e = os.MkdirAll(*home, 0700); e != nil {
		return e
	}
	if mode != "watch" {
		lock, err := hyperv.ExclusiveRunner(*home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	db, e := storage.Open(filepath.Join(*home, "hyperv.sqlite"))
	if e != nil {
		return e
	}
	defer db.Close()
	ledger, e := hyperv.OpenLedger(db.DB(), c)
	if e != nil {
		return e
	}
	if mode != "watch" {
		if e := ledger.RecoverInterrupted(ctx); e != nil {
			return e
		}
	}
	s := &hyperv.Service{Config: c, Ledger: ledger, Platform: hyperv.PowerShell{}}
	activeRouterURL, activeRouterUser, activeRouterPin, activeRouterPassword := *routerURL, *routerUser, *routerPin, ""
	if *routerSecret != "" {
		v, e := os.Open(*routerSecret)
		if e != nil {
			return e
		}
		p, e := io.ReadAll(io.LimitReader(v, 4097))
		v.Close()
		if e != nil {
			return e
		}
		if len(p) > 4096 {
			return errors.New("iKuai secret exceeds 4096 bytes")
		}
		activeRouterPassword = string(bytes.TrimRight(p, "\r\n"))
		clear(p)
	}
	if *routerSettingsPath != "" {
		if _, statErr := os.Stat(*routerSettingsPath); statErr == nil {
			if err := hostcontrol.CheckFile(*routerSettingsPath); err != nil {
				return fmt.Errorf("iKuai settings file permissions: %w", err)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		stored, err := os.ReadFile(*routerSettingsPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(stored) > 0 {
			if err := hostcontrol.CheckFile(*routerPasswordPath); err != nil {
				return fmt.Errorf("iKuai password file permissions: %w", err)
			}
			var storedConfig ikuai.StoredConfig
			if err := json.Unmarshal(stored, &storedConfig); err != nil {
				return fmt.Errorf("decode iKuai panel settings: %w", err)
			}
			activeRouterURL, activeRouterUser, activeRouterPin = storedConfig.URL, storedConfig.Username, storedConfig.TLSFingerprint
			passwordBytes, err := os.ReadFile(*routerPasswordPath)
			if err != nil {
				return fmt.Errorf("read iKuai panel password: %w", err)
			}
			activeRouterPassword = string(bytes.TrimRight(passwordBytes, "\r\n"))
			clear(passwordBytes)
		}
	}
	if activeRouterURL != "" || activeRouterUser != "" || activeRouterPin != "" || activeRouterPassword != "" {
		s.Router, e = ikuai.New(ikuai.Config{URL: activeRouterURL, Username: activeRouterUser, Password: activeRouterPassword, TLSFingerprint: activeRouterPin})
		if e != nil {
			return e
		}
		if *routerSettingsPath != "" {
			if _, statErr := os.Stat(*routerSettingsPath); errors.Is(statErr, os.ErrNotExist) {
				if err := hostcontrol.CheckDirectory(filepath.Dir(*routerSettingsPath)); err != nil {
					return err
				}
				data, err := json.Marshal(ikuai.StoredConfig{URL: activeRouterURL, Username: activeRouterUser, TLSFingerprint: activeRouterPin})
				if err != nil {
					return err
				}
				if err := os.WriteFile(*routerPasswordPath, []byte(activeRouterPassword), 0600); err != nil {
					return err
				}
				if err := os.WriteFile(*routerSettingsPath, data, 0600); err != nil {
					return err
				}
			} else if statErr != nil {
				return statErr
			}
		}
	}
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	if *guestConfig != "" {
		g, done, e := hyperv.StartNativeGuest(life, c, *guestConfig, ledger)
		if e != nil {
			return e
		}
		s.Guest = g
		s.Rescue = g.Rescue(life)
		defer func() {
			cancel()
			select {
			case err := <-done:
				if err != nil && !errors.Is(err, context.Canceled) {
					fmt.Fprintln(stderr, err)
				}
			case <-time.After(5 * time.Second):
			}
		}()
	}
	if *rescueConfig != "" {
		if mode != "stream" {
			return errors.New("native rescue requires a persistent stream")
		}
		nr, e := hyperv.NewNativeRescue(life, c, *rescueConfig)
		if e != nil {
			return e
		}
		s.Rescue = nr
	}
	if s.Rescue != nil && s.Router != nil {
		restore := func() error {
			reconcile, stop := context.WithTimeout(context.WithoutCancel(life), 30*time.Second)
			defer stop()
			return s.RestoreRescue(reconcile)
		}
		if err := restore(); err != nil {
			return err
		}
		defer func() {
			if err := restore(); err != nil {
				fmt.Fprintln(stderr, err)
			}
		}()
	}
	// Populate the common dashboard reads while the managed channel connects.
	go func() {
		for _, action := range []string{"list", "host", "network.host", "network.switches"} {
			ctx, stop := context.WithTimeout(life, 30*time.Second)
			_, _ = s.Execute(ctx, hyperv.Request{Action: action})
			stop()
			if life.Err() != nil {
				return
			}
		}
	}()
	failoverDone := make(chan struct{})
	go func() {
		defer close(failoverDone)
		s.RunFailover(life, func(err error) { fmt.Fprintln(stderr, err) })
	}()
	defer func() {
		cancel()
		<-failoverDone
	}()
	return run(life, s)
}

func openHyperVMode(life context.Context, s *hyperv.Service, mode string, interval time.Duration, in io.Reader, out io.Writer) error {
	var e error
	execute := func(r hyperv.Request) (json.RawMessage, error) {
		ttl := 45 * time.Second
		switch r.Action {
		case "nat.rescue":
			ttl = 90 * time.Second
		case "instance.create", "instance.delete", "backup.create", "backup.verify", "backup.restore", "disk.reinstall":
			ttl = 4 * time.Hour
		case "power", "snapshot.create", "snapshot.restore", "snapshot.delete":
			ttl = 5 * time.Minute
		}
		op, stop := context.WithTimeout(life, ttl)
		defer stop()
		return s.Execute(op, r)
	}
	switch mode {
	case "call":
		var r hyperv.Request
		if e = hyperv.Decode(in, &r); e != nil {
			return e
		}
		data, e := execute(r)
		if e != nil {
			return e
		}
		return hyperv.WriteJSON(out, data)
	case "watch":
		encode := json.NewEncoder(out)
		e = s.Watch(life, interval, func(v hyperv.InventoryEvent) error { return encode.Encode(v) })
		if errors.Is(e, context.Canceled) {
			return nil
		}
		return e
	case "stream":
		lines := bufio.NewScanner(in)
		lines.Buffer(make([]byte, 4096), 1<<20)
		encode := json.NewEncoder(out)
		for lines.Scan() {
			if life.Err() != nil {
				break
			}
			var r hyperv.Request
			response := map[string]any{}
			if e = hyperv.Decode(bytes.NewReader(lines.Bytes()), &r); e == nil {
				var data json.RawMessage
				data, e = execute(r)
				if e == nil {
					response["result"] = data
				}
			}
			if e != nil {
				response["error"] = e.Error()
			}
			if e = encode.Encode(response); e != nil {
				return e
			}
		}
		return lines.Err()
	}
	return nil
}
