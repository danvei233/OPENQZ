package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
	"openqz/controller/internal/hostdesktop"
	"openqz/controller/internal/hostpipe"
)

func main() {
	if err := launch(); err != nil {
		message, _ := windows.UTF16PtrFromString(fmt.Sprintf("打开本机控制台失败：%v", err))
		title, _ := windows.UTF16PtrFromString("OpenQZ Controller")
		windows.MessageBox(0, message, title, windows.MB_ICONERROR)
	}
}

func launch() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	if !windows.GetCurrentProcessToken().IsElevated() {
		run, _ := windows.UTF16PtrFromString("runas")
		file, _ := windows.UTF16PtrFromString(exe)
		cwd, _ := windows.UTF16PtrFromString(dir)
		return windows.ShellExecute(0, run, file, nil, cwd, windows.SW_SHOWNORMAL)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lock sync.RWMutex
	var window context.Context
	withWindow := func(action func(context.Context)) {
		lock.RLock()
		defer lock.RUnlock()
		if window != nil {
			action(window)
		}
	}
	transport := hostpipe.Transport()
	defer transport.CloseIdleConnections()
	host := &machine{
		dir: dir, system: system, identity: filepath.Join(dir, "state", "identity.json"),
		transport: transport, quit: func() { withWindow(runtime.Quit) },
	}
	return wails.Run(&options.App{
		Title: "OpenQZ Controller · Hyper-V", Width: 1360, Height: 860, MinWidth: 660, MinHeight: 560,
		BackgroundColour: options.NewRGB(10, 10, 10),
		OnStartup: func(c context.Context) {
			lock.Lock()
			window = c
			lock.Unlock()
		},
		OnShutdown: func(context.Context) { cancel() },
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "15a444e9-eaab-40e9-af4d-e54be8a06cdb",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				withWindow(func(c context.Context) { runtime.WindowUnminimise(c); runtime.WindowShow(c) })
			},
		},
		AssetServer: &assetserver.Options{Handler: hostdesktop.New(ctx, host, hostpipe.Proxy(transport))},
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
	})
}
