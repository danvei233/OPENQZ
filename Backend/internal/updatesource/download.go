package updatesource

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Download returns a verified, still-compressed file. The caller owns it on
// success. Never mix files from different mirrors, even after a bad signature.
func (r *Release) Download(ctx context.Context, dir string, progress func(source string, percent int), verify func(path string, sums, sig []byte) error) (string, string, error) {
	if r == nil || len(r.mirrors) == 0 || verify == nil {
		return "", "", errors.New("缺少更新源或校验程序")
	}
	var failures []error
	for _, c := range r.mirrors {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		name := c.source.name
		if progress != nil {
			progress(name, 0)
		}
		path, err := c.download(ctx, dir, progress, verify)
		if err == nil {
			if progress != nil {
				progress(name, 100)
			}
			return path, name, nil
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		failures = append(failures, fmt.Errorf("%s: %w", name, err))
	}
	return "", "", errors.Join(failures...)
}

func (c candidate) metadata(ctx context.Context, id int64, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := c.source.DownloadReleaseAsset(ctx, c.release, id)
	if err != nil {
		return nil, err
	}
	return readSmall(body, limit)
}

func (c candidate) download(ctx context.Context, dir string, progress func(string, int), verify func(string, []byte, []byte) error) (string, error) {
	sums, err := c.metadata(ctx, sumsID, maxSumsSize)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	sig, err := c.metadata(ctx, signatureID, maxSigSize)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS.sig: %w", err)
	}
	body, err := c.source.DownloadReleaseAsset(ctx, c.release, c.release.AssetID)
	if err != nil {
		return "", err
	}
	defer body.Close()

	file, err := os.CreateTemp(dir, ".openqz-update-*.gz")
	if err != nil {
		return "", err
	}
	path := file.Name()
	size := int64(c.release.AssetByteSize)
	var dst io.Writer = file
	if progress != nil {
		dst = io.MultiWriter(file, &progressWriter{source: c.source.name, report: progress, total: size})
	}
	n, err := io.Copy(dst, io.LimitReader(body, size+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && n != size {
		err = errors.New("更新包大小与发布信息不符")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = verify(path, sums, sig)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

type progressWriter struct {
	source      string
	report      func(string, int)
	total, done int64
	percent     int
}

func (p *progressWriter) Write(data []byte) (int, error) {
	p.done += int64(len(data))
	next := min(99, int(100*p.done/p.total))
	if next > p.percent {
		p.percent = next
		p.report(p.source, next)
	}
	return len(data), nil
}
