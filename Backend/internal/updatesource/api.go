package updatesource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/creativeprojects/go-selfupdate"
)

const (
	packageID      = 1
	sumsID         = 2
	signatureID    = 3
	maxPackageSize = 256 << 20
	maxIndexSize   = 8 << 20
	maxSumsSize    = 1 << 20
	maxSigSize     = 4 << 10
)

func (m mirror) trusted(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil {
		return false
	}
	switch m.name {
	case "cnb":
		return u.Host == "cnb.cool" || u.Host == "asset.cnb.cool"
	case "github":
		return u.Host == "api.github.com" || u.Host == "github.com" || u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com"
	}
	return false
}

func (m mirror) client(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, Timeout: 3 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 5 || !m.trusted(req.URL) {
				return errors.New("不允许的更新源重定向")
			}
			return nil
		},
	}
}

func (s source) get(ctx context.Context, address, accept string, limit int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || !s.trusted(req.URL) {
		return nil, errors.New("更新源地址无效")
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "OpenQZ-Updater")
	req.Header.Set("Accept-Encoding", "identity")
	res, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Redirect targets can contain temporary credentials.
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("更新源请求超时")
		}
		return nil, errors.New("更新源请求失败或重定向不受信任")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("更新源返回 HTTP %d", res.StatusCode)
	}
	if res.ContentLength > limit {
		res.Body.Close()
		return nil, errors.New("更新源响应过大")
	}
	return res.Body, nil
}

func readSmall(body io.ReadCloser, limit int64) ([]byte, error) {
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("更新源响应过大")
	}
	return data, nil
}

// Both providers expose this subset of the GitHub releases format. Ignore
// provider-supplied URLs, IDs and prerelease flags; the tag defines the channel.
type entry struct {
	Tag         string    `json:"tag_name"`
	Draft       bool      `json:"draft"`
	Notes       string    `json:"body"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// Unlike the installer tarball, this asset contains only the gzipped executable.
var packageName = regexp.MustCompile(`^OpenQZ-Master-[a-z0-9]+-[a-z0-9]+\.gz$`)

func (s source) release(e entry) *selfupdate.HttpRelease {
	if e.Draft || !strings.HasPrefix(e.Tag, "v") && !strings.HasPrefix(e.Tag, "V") {
		return nil
	}
	v, err := version(e.Tag)
	if err != nil || !s.beta && v.Prerelease() != "" {
		return nil
	}
	r := &selfupdate.HttpRelease{
		TagName: e.Tag, Name: e.Tag, ReleaseNotes: e.Notes, PublishedAt: e.PublishedAt, Prerelease: v.Prerelease() != "",
	}
	var sums, sig bool
	for _, a := range e.Assets {
		switch a.Name {
		case "SHA256SUMS":
			sums = true
		case "SHA256SUMS.sig":
			sig = true
		default:
			if packageName.MatchString(a.Name) && a.Size > 0 && a.Size <= maxPackageSize {
				r.Assets = append(r.Assets, &selfupdate.HttpAsset{ID: packageID, Name: a.Name, Size: int(a.Size), URL: s.download + e.Tag + "/" + a.Name})
			}
		}
	}
	if !sums || !sig || len(r.Assets) == 0 {
		return nil
	}
	return r
}

func (s source) ListReleases(ctx context.Context, _ selfupdate.Repository) ([]selfupdate.SourceRelease, error) {
	var releases []selfupdate.SourceRelease
	for page := 1; page <= 5; page++ {
		body, err := s.get(ctx, fmt.Sprintf("%s&page=%d", s.list, page), s.accept, maxIndexSize)
		if err != nil {
			return nil, err
		}
		data, err := readSmall(body, maxIndexSize)
		if err != nil {
			return nil, err
		}
		var entries []entry
		if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
			return nil, errors.New("无法解析更新源版本列表")
		}
		for _, e := range entries {
			if r := s.release(e); r != nil {
				releases = append(releases, r)
			}
		}
		if len(entries) < 100 {
			break
		}
	}
	return releases, nil
}

func (s source) DownloadReleaseAsset(ctx context.Context, r *selfupdate.Release, id int64) (io.ReadCloser, error) {
	if r == nil {
		return nil, selfupdate.ErrInvalidRelease
	}
	name, limit := r.AssetName, int64(r.AssetByteSize)
	switch id {
	case packageID:
	case sumsID:
		name, limit = "SHA256SUMS", maxSumsSize
	case signatureID:
		name, limit = "SHA256SUMS.sig", maxSigSize
	default:
		return nil, selfupdate.ErrInvalidRelease
	}
	return s.get(ctx, s.download+r.Name+"/"+name, "application/octet-stream", limit)
}
