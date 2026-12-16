//go:build !headless && (production || dev) && (windows || darwin || linux)

package controller

import (
	"html"
	"net/http"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// OpenDesktop runs the Wails event loop on the calling (main) thread.
// The one-page bootstrap navigates to the same origin used by the browser
// controller; session cookies, Origin checks and SSE work identically.
func OpenDesktop(raw string) error {
	u, err := localTarget(raw)
	if err != nil {
		return err
	}
	page := []byte(`<!doctype html><html lang="zh-CN"><head><meta charset="UTF-8"><meta name="referrer" content="no-referrer"><meta http-equiv="refresh" content="0;url=` + html.EscapeString(u.String()) + `"><style>html{color-scheme:dark;background:#0a0a0a;color:#fafafa;font:14px system-ui}</style><title>OpenQZ</title></head><body>正在打开宿主机控制台…</body></html>`)
	bootstrap := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || (r.URL.Path != "/" && r.URL.Path != "/index.html") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(page)
	})
	return wails.Run(&options.App{
		Title: "OpenQZ · 宿主机控制台", Width: 1440, Height: 900,
		MinWidth: 620, MinHeight: 540, BackgroundColour: options.NewRGB(10, 10, 10),
		AssetServer: &assetserver.Options{Handler: bootstrap},
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
	})
}
