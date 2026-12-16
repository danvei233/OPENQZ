package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"openqz/controller/internal/bundle"
	"openqz/controller/internal/domain/plugin"
)

type LogoStore interface {
	Put([]byte) (string, error)
	Get(string) ([]byte, error)
}

func (m *Manager) SetLogo(p string, data []byte) (string, error) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.RLock()
	v := m.items[p]
	m.mu.RUnlock()
	if v == nil {
		return "", ErrMissing
	}
	if v.archive.Manifest.Logo != "runtime" || m.logos == nil {
		return "", errors.New("plugin has not declared a runtime logo")
	}
	key, e := m.logos.Put(data)
	if e != nil {
		return "", e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if key != v.record.LogoDigest {
		if e = m.store.SetLogo(m.ctx, v.record.ID, key); e != nil {
			return "", e
		}
		v.record.LogoDigest = key
	}
	return key, nil
}

func (m *Manager) Logo(p, key string) ([]byte, error) {
	m.mu.RLock()
	v := m.items[p]
	ok := v != nil && v.logoKey() == key && key != ""
	m.mu.RUnlock()
	if !ok || m.logos == nil {
		return nil, ErrMissing
	}
	b, e := m.logos.Get(key)
	if e != nil {
		return nil, ErrMissing
	}
	return b, nil
}

func (v *entry) logoKey() string {
	if v.archive.Manifest.Logo == "runtime" {
		return v.record.LogoDigest
	}
	return v.bundledLogo
}

func (m *Manager) Pin(p string, pinned bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.items[p]
	if v == nil {
		return ErrMissing
	}
	if p == Core {
		return errors.New("the kernel is already part of the workspace")
	}
	if e := m.store.SetPinned(m.ctx, v.record.ID, pinned); e != nil {
		return e
	}
	v.record.Pinned = pinned
	return nil
}

func (m *Manager) WebFile(p, rev, name string) ([]byte, error) {
	if !bundle.WebAssetName(name) {
		return nil, ErrMissing
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	v := m.items[p]
	if v == nil || v.active == nil || !v.record.Enabled || v.active.archiveDigest != rev {
		return nil, ErrMissing
	}
	b, ok := v.active.web[name]
	if !ok {
		return nil, ErrMissing
	}
	return b, nil
}

// CallWeb invokes only an explicitly exposed function of the running plugin.
func (m *Manager) CallWeb(ctx context.Context, p, rev, pageID, name string, input json.RawMessage) (json.RawMessage, error) {
	if len(input) > 65536 || len(input) > 0 && !json.Valid(input) {
		return nil, errors.New("invalid input")
	}
	if len(input) == 0 {
		input = json.RawMessage("null")
	}
	m.mu.RLock()
	v := m.items[p]
	if v == nil || v.active == nil || !v.record.Enabled || v.active.archiveDigest != rev {
		m.mu.RUnlock()
		return nil, ErrMissing
	}
	page, ok := v.archive.Manifest.WebPageByID(pageID)
	allowed := ok && slices.Contains(page.Calls, name)
	function, known := findFunction(v.archive.Manifest, name)
	method := m.cs.ProtoMethod(v.archive.Manifest.Types, function.Proto)
	proc := v.active.proc
	m.mu.RUnlock()
	if !allowed || !known {
		return nil, errors.New("function is not exposed to this plugin page")
	}
	timeout := 5 * time.Second
	if p == "com.openqz.hyperv" || strings.HasPrefix(p, "com.openqz.hyperv.") {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, e := m.invokeFunction(ctx, p, proc, function, method, input)
	if len(out) > 65536 {
		return nil, errors.New("plugin page result exceeds 64 KiB")
	}
	return out, e
}

// ConfigError carries a validation error across the management transport.
type ConfigError = plugin.ConfigError
