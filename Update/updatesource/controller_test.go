package updatesource

import (
	"net/http"
	"runtime"
	"strings"
	"testing"
)

// A newer release without the controller must not turn into a master download.
func TestControllerChoosesOnlyItsOwnAsset(t *testing.T) {
	name := "OpenQZ-Controller-PVE-linux-" + runtime.GOARCH + ".gz"
	if runtime.GOOS == "windows" {
		name = "OpenQZ-Controller-HyperV-windows-" + runtime.GOARCH + ".gz"
	}
	mixed := strings.Replace(listing("v2.1.0"), `"assets":[`, `"assets":[{"name":"`+name+`","size":73},`, 1)
	tr := transportFunc(func(*http.Request) *http.Response {
		return response(200, "["+listing("v3.0.0")+","+mixed+"]")
	})
	got, _, err := Controller.check(t.Context(), "auto", "release", tr)
	if err != nil || got == nil || got.Tag != "v2.1.0" || got.Size != 73 || len(got.mirrors) != 2 || got.mirrors[0].release.AssetName != name {
		t.Fatalf("expected controller v2.1.0 on both mirrors; got %+v, %v", got, err)
	}
	if master, _, err := Master.check(t.Context(), "auto", "release", tr); err != nil || master == nil || master.Tag != "v3.0.0" || master.Size != 4 {
		t.Fatalf("master should still discover v3.0.0: %+v %v", master, err)
	}
}
