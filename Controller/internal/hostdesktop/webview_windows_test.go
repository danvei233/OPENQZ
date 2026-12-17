//go:build production

package hostdesktop

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/panel"
	"openqz/controller/panelweb"
)

// Exercise the same WebView2 request adapter as the MSI. No Hyper-V role,
// credentials, external network access or service installation is required.
func TestWebViewPairing(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	host := &simulatedHost{claim: make(chan struct{})}
	manager, store, err := bootstrap.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer manager.Close()
	engine := (&panel.Server{Manager: manager, Gate: panel.NewGate("", ""), Shutdown: func() {}}).TrustedEngine(panelweb.Assets())
	app := New(t.Context(), host, engine)
	var claim, ready sync.Once
	result := make(chan string, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claim":
			claim.Do(func() { close(host.claim) })
		case "/result":
			result <- r.URL.Query().Get("outcome")
		default:
			app.ServeHTTP(w, r)
		}
	})
	err = wails.Run(&options.App{
		Title: "OpenQZ test", StartHidden: true, Width: 1360, Height: 860,
		Windows:     &windows.Options{WebviewUserDataPath: t.TempDir()},
		AssetServer: &assetserver.Options{Handler: handler},
		OnStartup: func(ctx context.Context) {
			go func() {
				defer wruntime.Quit(ctx)
				select {
				case outcome := <-result:
					if outcome != "pass" {
						t.Errorf("WebView2: %s", outcome)
					}
				case <-time.After(20 * time.Second):
					t.Error("WebView2 startup timed out")
				}
			}()
		},
		OnDomReady: func(ctx context.Context) {
			ready.Do(func() {
				wruntime.WindowExecJS(ctx, `(async () => {
					const wait = async test => {
						for (let i=0;i<60;i++) {
							if (test()) return;
							await new Promise(resolve=>setTimeout(resolve,100));
						}
						throw Error(document.body.innerText.slice(0,300));
					};
					try {
						await wait(()=>!!document.querySelector("#address"));
						document.querySelector("#address").value="https://panel.example.com";
						document.querySelector("form").requestSubmit();
						await wait(()=>document.querySelector("#code")?.textContent==="012345");
						await fetch("/claim");
						await wait(()=>document.querySelector(".rail-host")?.textContent.includes("windows/amd64"));
						document.querySelector("#unbind").click();
						await wait(()=>!!document.querySelector("#confirm"));
						document.querySelector("#confirm").click();
						await wait(()=>!!document.querySelector("#address") && !document.querySelector("#unbind"));
						await fetch("/result?outcome=pass");
					} catch(e) { await fetch("/result?outcome="+encodeURIComponent(e.message)); }
				})()`)
			})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
