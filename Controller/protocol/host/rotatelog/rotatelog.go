// Package rotatelog bounds the diagnostic files owned by one OpenQZ process.
package rotatelog

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type entry struct {
	size     int64
	modified time.Time
	archive  bool
}

// Directory accounts for all active streams and their archives together.
// Each directory has a single writer; no directory walk is needed per event.
type Directory struct {
	mu                    sync.Mutex
	dir, pattern          string
	perFile, budget, used int64
	files                 map[string]entry
}

func limit(name string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback << 20, nil
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s 需设置为正整数，单位 MiB", name)
	}
	return n << 20, nil
}

// Open accepts a base-name glob such as "openqz.log" or "*.jsonl".
func Open(dir, pattern string) (*Directory, error) {
	perFile, err := limit("OPENQZ_LOG_FILE_MB", 4)
	if err != nil {
		return nil, err
	}
	total, err := limit("OPENQZ_LOG_TOTAL_MB", 64)
	if err != nil {
		return nil, err
	}
	return open(dir, pattern, min(perFile, total), total)
}

func open(dir, pattern string, perFile, total int64) (*Directory, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	d := &Directory{dir: dir, pattern: pattern, perFile: perFile, budget: total, files: make(map[string]entry)}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := f.Name()
		base := name
		if ext := filepath.Ext(name); len(ext) > 1 {
			if _, err := strconv.ParseUint(ext[1:], 10, 64); err == nil {
				base = strings.TrimSuffix(name, ext) // includes the previous .jsonl.1 format
			}
		}
		if !d.matches(base) || !f.Type().IsRegular() {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		d.files[name] = entry{info.Size(), info.ModTime(), base != name}
		d.used += info.Size()
		if info.Size() > perFile {
			if err := d.remove(name); err != nil {
				return nil, err
			}
		}
	}
	return d, d.reserve("", 0)
}

func (d *Directory) matches(name string) bool {
	match, _ := filepath.Match(d.pattern, name)
	return match && filepath.IsLocal(name) && filepath.Base(name) == name
}

func (d *Directory) remove(name string) error {
	err := os.Remove(filepath.Join(d.dir, name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	d.used -= d.files[name].size
	delete(d.files, name)
	return nil
}

// Prefer archives. A large number of inactive plugins can also exhaust the
// shared budget without any one plugin ever having rotated.
func (d *Directory) reserve(active string, size int64) error {
	if size <= d.budget-d.used {
		return nil
	}
	for _, archive := range []bool{true, false} {
		for size > d.budget-d.used {
			var oldest string
			for name, f := range d.files {
				if name == active || f.archive != archive {
					continue
				}
				if oldest == "" || f.modified.Before(d.files[oldest].modified) {
					oldest = name
				}
			}
			if oldest == "" {
				break
			}
			if err := d.remove(oldest); err != nil {
				return err
			}
		}
	}
	if size > d.budget-d.used {
		return errors.New("运行日志已超过总量上限")
	}
	return nil
}

type stream struct {
	d    *Directory
	name string
}

func (d *Directory) Writer(name string) io.Writer { return stream{d, name} }

func (s stream) Write(p []byte) (int, error) {
	d, name := s.d, s.name
	if !d.matches(name) {
		return 0, os.ErrInvalid
	}
	size := int64(len(p))
	if size > d.perFile {
		return 0, errors.New("单条日志超过文件大小上限")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	path := filepath.Join(d.dir, name)
	f := d.files[name]
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		d.used -= f.size
		f = entry{}
		delete(d.files, name)
	case err != nil:
		return 0, err
	case !info.Mode().IsRegular():
		return 0, os.ErrInvalid
	default:
		d.used += info.Size() - f.size
		f.size = info.Size()
		d.files[name] = f
	}
	if f.size+size > d.perFile {
		id := time.Now().UnixNano()
		for {
			archive := name + "." + strconv.FormatInt(id, 10)
			if _, exists := d.files[archive]; !exists {
				if err := os.Rename(path, filepath.Join(d.dir, archive)); err != nil {
					return 0, err
				}
				f.archive = true
				d.files[archive] = f
				delete(d.files, name)
				f = entry{}
				break
			}
			id++
		}
	}
	if err := d.reserve(name, size); err != nil {
		return 0, err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	n, err := out.Write(p)
	f.modified = time.Now()
	f.size += int64(n)
	d.used += int64(n)
	d.files[name] = f
	return n, errors.Join(err, out.Close())
}
