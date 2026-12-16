package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"openqz/controller/internal/bundle"
	"openqz/controller/sdk"
)

// RegisterBuiltin exposes a service owned by the controller process using the
// same presentation and function contracts as installed plugins.
func (m *Manager) RegisterBuiltin(manifest sdk.Manifest, web map[string][]byte, process Process) error {
	if process == nil || manifest.Package == "" || manifest.Package == Core {
		return errors.New("invalid built-in plugin")
	}
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.items[manifest.Package]; exists {
		return errors.New("plugin package already registered")
	}
	record, err := m.store.LoadOrCreate(m.ctx, Record{Package: manifest.Package, Config: "{}", Switches: "{}"})
	if err != nil {
		return err
	}
	record.Enabled = true
	hash := sha256.New()
	for _, page := range manifest.DeclaredWebPages() {
		hash.Write([]byte(page.Entry))
		hash.Write(web[page.Entry])
	}
	life, cancel := context.WithCancel(m.ctx)
	m.items[manifest.Package] = &entry{archive: bundle.Archive{Manifest: manifest}, record: record, off: map[string]bool{}, status: "running", builtin: true,
		active: &active{proc: process, ctx: life, cancel: cancel, archiveDigest: hex.EncodeToString(hash.Sum(nil)), web: web}}
	return nil
}
