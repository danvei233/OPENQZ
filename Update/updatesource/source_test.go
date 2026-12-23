package updatesource

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) *http.Response

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func response(status int, data string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(data)), ContentLength: -1}
}

const pkg = "OpenQZ-Master-" + runtime.GOOS + "-" + runtime.GOARCH + ".gz"

func listing(tag string) string {
	return fmt.Sprintf(`{"tag_name":%q,"name":"v100.0.0","body":"test notes","published_at":"2026-12-01T09:00:00Z","prerelease":true,
    "assets":[{"name":"OpenQZ-Master-%s-%s.tar.gz","size":300},{"name":%q,"size":4,"browser_download_url":"http://127.0.0.1/fake"},{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]}`, tag, runtime.GOOS, runtime.GOARCH, pkg)
}

func TestVersionComparison(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "V1.0.0", 0},
		{"V1.0.0", "1.0.0-beta.12", 1},
		{"v1.9.0", "v1.10.0-beta.1", -1},
		{"v1.10.0-beta.2", "v1.10.0-beta.10", -1},
	} {
		if got, err := Compare(tc.a, tc.b); err != nil || got != tc.want {
			t.Errorf("Compare(%q,%q) = %d, %v", tc.a, tc.b, got, err)
		}
	}
	for _, bad := range []string{"v1.0", "vv1.2.3", "v01.0.0", "v1.2.3-beta.02", "v1.2.3-rc.1", "v1.2.3+local", "dev"} {
		if _, err := Compare("v1.2.3", bad); err == nil {
			t.Errorf("accepted invalid version: %s", bad)
		}
	}
}

func TestChannelAndPlatform(t *testing.T) {
	data := "[" + strings.Join([]string{
		listing("V1.0.9"), listing("v1.0.10"), listing("v1.1.0-beta.10"),
		strings.Replace(listing("v1.1.0-beta.2"), "true", "false", 1),
		listing("untagged-v4.0.0"), listing("4.0.0"), listing("v4.0.0-alpha.1"), listing("v4.0.0-beta"),
		strings.Replace(listing("v5.0.0"), "SHA256SUMS.sig", "unsigned", 1),
		strings.Replace(listing("v6.0.0"), pkg, "OpenQZ-Master-unsupported-s390x.gz", 1),
		strings.Replace(listing("v7.0.0"), `"prerelease"`, `"draft"`, 1),
	}, ",") + "]"
	tr := transportFunc(func(req *http.Request) *http.Response {
		if req.URL.Host != "cnb.cool" || req.URL.Path != "/XiaoheiCloud/openqz/-/releases" || req.Header.Get("Accept") != "application/vnd.cnb.api+json" {
			t.Errorf("unexpected request %v", req)
		}
		return response(200, data)
	})
	for channel, tag := range map[string]string{"": "v1.0.10", "release": "v1.0.10", "beta": "v1.1.0-beta.10"} {
		got, status, err := Master.check(t.Context(), "cnb", channel, tr)
		if err != nil || got == nil || got.Tag != tag || got.Size != 4 || len(status) != 1 || got.PublishedAt != "2026-12-01T09:00:00Z" || got.Notes != "test notes" {
			t.Fatalf("%s: %+v, %+v, err %v", channel, got, status, err)
		}
	}
}

func TestNewestTagAcrossSources(t *testing.T) {
	for _, tc := range []struct {
		cnb, github string
		want        []string
	}{
		{"v1.2.3", "v1.2.3", []string{"cnb", "github"}},
		{"v1.2.3", "v1.2.2", []string{"cnb"}},
		{"v1.2.2", "v1.2.3", []string{"github"}},
		{"v1.2.3", "V1.2.3", []string{"cnb"}},
	} {
		tr := transportFunc(func(req *http.Request) *http.Response {
			tag := tc.cnb
			if req.URL.Host == "api.github.com" {
				tag = tc.github
			}
			return response(200, "["+listing(tag)+"]")
		})
		got, _, err := Master.check(t.Context(), "auto", "beta", tr)
		if err != nil || got == nil || got.Tag != "v1.2.3" || !slices.Equal(got.Sources, tc.want) {
			t.Errorf("sources for %+v: %+v, %v", tc, got, err)
		}
	}
}

func TestBlockedRedirectAndSourcePin(t *testing.T) {
	for _, dest := range []string{"http://asset.cnb.cool/file", "https://127.0.0.1/admin", "https://github.com/file", "https://cnb.cool.example/file", "https://user@asset.cnb.cool/file", "https://cnb.cool:8080/file"} {
		tr := transportFunc(func(req *http.Request) *http.Response {
			switch req.URL.String() {
			case "https://cnb.cool/XiaoheiCloud/openqz/-/releases?page_size=100&page=1":
				resp := response(302, "")
				resp.Header.Set("Location", dest)
				return resp
			case "https://api.github.com/repos/danvei233/OPENQZ/releases?per_page=100&page=1":
				return response(200, "["+listing("V1.2.3")+"]")
			default:
				t.Errorf("unexpected request: %s", req.URL)
				return response(500, "")
			}
		})
		got, status, err := Master.check(t.Context(), "auto", "release", tr)
		if err != nil || got == nil || got.Tag != "V1.2.3" || len(status) != 2 || status[0].Error == "" || status[1].Error != "" {
			t.Errorf("unexpected fallback %+v, %+v, %v", got, status, err)
		}
		if _, status, err := Master.check(t.Context(), "cnb", "release", tr); err == nil || len(status) != 1 {
			t.Errorf("source pin ignored: %v, %v", status, err)
		}
	}
}

func TestDownloadRetriesWithMatchingBundle(t *testing.T) {
	tr := transportFunc(func(req *http.Request) *http.Response {
		name := path.Base(req.URL.Path)
		if name == "releases" {
			return response(200, "["+listing("V1.2.3")+"]")
		}
		if !strings.Contains(req.URL.Path, "/releases/download/V1.2.3/") {
			t.Errorf("wrong download path %s", req.URL)
		}
		switch req.URL.Host {
		case "cnb.cool":
			redirect := response(302, "")
			redirect.Header.Set("Location", "https://asset.cnb.cool"+req.URL.Path)
			return redirect
		case "asset.cnb.cool", "github.com":
			prefix := "good"
			if req.URL.Host == "asset.cnb.cool" {
				prefix = "fail"
			}
			switch name {
			case "SHA256SUMS":
				return response(200, prefix+" sums\n")
			case "SHA256SUMS.sig":
				return response(200, prefix+"\x00sig")
			case pkg:
				return response(200, prefix)
			}
		}
		t.Errorf("unexpected download %s", req.URL)
		return response(404, "")
	})
	release, _, err := Master.check(t.Context(), "auto", "release", tr)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var tried, completed []string
	actual, source, err := release.Download(t.Context(), dir, func(source string, p int) {
		if p == 100 {
			completed = append(completed, source)
		}
	}, func(file string, sums, sig []byte) error {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Error(err)
			return err
		}
		tried = append(tried, string(b))
		if string(sums) != string(b)+" sums\n" || string(sig) != string(b)+"\x00sig" {
			t.Error("mixed releases or transformed metadata")
		}
		if string(b) == "fail" {
			return errors.New("bad signature")
		}
		return nil
	})
	entries, readErr := os.ReadDir(dir)
	if err != nil || readErr != nil || len(entries) != 1 || actual == "" || source != "github" || !slices.Equal(completed, []string{"github"}) || !slices.Equal(tried, []string{"fail", "good"}) {
		t.Fatalf("download %s (%v, %v), files: %v, verified %v, completed %v", actual, err, readErr, entries, tried, completed)
	}
}

func TestDownloadRejectsBadLengths(t *testing.T) {
	for _, body := range []string{"", "abc", "abcde"} {
		tr := transportFunc(func(req *http.Request) *http.Response {
			if path.Base(req.URL.Path) == "releases" {
				return response(200, "["+listing("v1.0.0")+"]")
			}
			return response(200, body)
		})
		r, _, err := Master.check(t.Context(), "github", "release", tr)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		_, _, err = r.Download(t.Context(), dir, nil, func(string, []byte, []byte) error { t.Fatal("unexpected verification"); return nil })
		entries, readErr := os.ReadDir(dir)
		if err == nil || readErr != nil || len(entries) != 0 {
			t.Errorf("incorrect size accepted or file leaked: %v, %v", entries, err)
		}
	}
}
