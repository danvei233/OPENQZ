// Package updatesource discovers signed OpenQZ releases on the public mirrors.
package updatesource

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/creativeprojects/go-selfupdate"
)

// Product is chosen by the executable, never by an API caller or mirror.
type Product uint8

const (
	Master Product = iota
	Controller
)

func (p Product) Asset() string {
	switch {
	case p == Master:
		return "OpenQZ-Master-" + runtime.GOOS + "-" + runtime.GOARCH + ".gz"
	case p == Controller && runtime.GOOS == "windows":
		return "OpenQZ-Controller-HyperV-windows-" + runtime.GOARCH + ".gz"
	case p == Controller && runtime.GOOS == "linux":
		return "OpenQZ-Controller-PVE-linux-" + runtime.GOARCH + ".gz"
	}
	return ""
}

type Release struct {
	Tag         string   `json:"tag"`
	Notes       string   `json:"notes"`
	PublishedAt string   `json:"published_at"`
	Size        int64    `json:"size"`
	Sources     []string `json:"sources"`
	mirrors     []candidate
}

type Status struct {
	Name      string `json:"name"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error"`
}

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-beta\.[0-9]+)?$`)

func version(tag string) (*semver.Version, error) {
	value := tag
	if strings.HasPrefix(tag, "v") || strings.HasPrefix(tag, "V") {
		value = tag[1:]
	}
	if !versionPattern.MatchString(value) {
		return nil, errors.New("无效的 OpenQZ 版本号")
	}
	return semver.StrictNewVersion(value)
}

// Compare accepts both release tags and the unprefixed build version.
func Compare(a, b string) (int, error) {
	left, err := version(a)
	if err != nil {
		return 0, err
	}
	right, err := version(b)
	if err != nil {
		return 0, err
	}
	return left.Compare(right), nil
}

type mirror struct {
	name, repo, list, download, accept string
}

var mirrors = []mirror{
	{
		name: "cnb", repo: "XiaoheiCloud/openqz",
		list:     "https://cnb.cool/XiaoheiCloud/openqz/-/releases?page_size=100",
		download: "https://cnb.cool/XiaoheiCloud/openqz/-/releases/download/",
		accept:   "application/vnd.cnb.api+json",
	},
	{
		name: "github", repo: "danvei233/OPENQZ",
		list:     "https://api.github.com/repos/danvei233/OPENQZ/releases?per_page=100",
		download: "https://github.com/danvei233/OPENQZ/releases/download/",
		accept:   "application/vnd.github+json",
	},
}

type source struct {
	mirror
	product Product
	client  *http.Client
	beta    bool
}

type candidate struct {
	source  source
	release *selfupdate.Release
}

// Check returns a nil release without error if a reachable source has no
// eligible build. Statuses and download order are independent of response time.
func (p Product) Check(ctx context.Context, name, channel string) (*Release, []Status, error) {
	return p.check(ctx, name, channel, http.DefaultTransport)
}

func (p Product) check(ctx context.Context, name, channel string, transport http.RoundTripper) (*Release, []Status, error) {
	if p.Asset() == "" {
		return nil, nil, errors.New("当前平台没有适用的更新包")
	}
	if channel != "" && channel != "release" && channel != "beta" {
		return nil, nil, errors.New("未知的更新通道")
	}
	var candidates []candidate
	for _, m := range mirrors {
		if name == "" || name == "auto" || name == m.name {
			candidates = append(candidates, candidate{source: source{m, p, m.client(transport), channel == "beta"}})
		}
	}
	if len(candidates) == 0 {
		return nil, nil, errors.New("未知的更新源")
	}

	statuses := make([]Status, len(candidates))
	var wg sync.WaitGroup
	for i := range candidates {
		wg.Go(func() {
			s := candidates[i].source
			start := time.Now()
			release, err := s.latest(ctx)
			statuses[i] = Status{Name: s.name, LatencyMS: time.Since(start).Milliseconds()}
			if err != nil {
				statuses[i].Error = err.Error()
				return
			}
			candidates[i].release = release
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, statuses, err
	}

	var latest *Release
	var failed int
	for i, c := range candidates {
		if statuses[i].Error != "" {
			failed++
			continue
		}
		r := c.release
		if r == nil {
			continue
		}
		// Name preserves the exact, case-sensitive tag used by each host.
		if latest == nil || r.GreaterThan(latest.Tag[1:]) {
			latest = &Release{Tag: r.Name, Notes: r.ReleaseNotes, Size: int64(r.AssetByteSize)}
			if !r.PublishedAt.IsZero() {
				latest.PublishedAt = r.PublishedAt.Format(time.RFC3339)
			}
		}
		if latest.Tag == r.Name {
			latest.mirrors = append(latest.mirrors, c)
			latest.Sources = append(latest.Sources, c.source.name)
		}
	}
	if failed == len(candidates) {
		return nil, statuses, errors.New("更新源均不可用")
	}
	return latest, statuses, nil
}

func (s source) latest(ctx context.Context) (*selfupdate.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	up, err := selfupdate.NewUpdater(selfupdate.Config{Source: s, Prerelease: s.beta})
	if err != nil {
		return nil, err
	}
	release, found, err := up.DetectLatest(ctx, selfupdate.ParseSlug(s.repo))
	if err != nil || !found {
		return nil, err
	}
	if release.AssetName != s.product.Asset() {
		return nil, errors.New("更新包平台不匹配")
	}
	return release, nil
}
