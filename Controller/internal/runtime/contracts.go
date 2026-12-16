package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"openqz/controller/internal/bundle"
	"openqz/controller/internal/domain/plugin"
)

type ContractProvider struct {
	Package string `json:"package"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Enabled bool   `json:"enabled"`
}

type ContractView struct {
	bundle.Contract
	BuiltIn        bool                            `json:"built_in"`
	RoutePrefix    string                          `json:"route_prefix"`
	ActiveProvider string                          `json:"active_provider,omitempty"`
	Providers      []ContractProvider              `json:"providers"`
	InputSchemas   map[string][]ContractInputField `json:"input_schemas,omitempty"`
}

type ContractInputField struct {
	Name     string `json:"name"`
	JSONName string `json:"json_name"`
	Kind     string `json:"kind"`
	Repeated bool   `json:"repeated,omitempty"`
	Map      bool   `json:"map,omitempty"`
	Required bool   `json:"required"`
}

func (m *Manager) Contracts() []ContractView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	names := slices.Sorted(maps.Keys(m.cs))
	plugins := make([]*entry, 0, len(m.items))
	for _, item := range m.items {
		plugins = append(plugins, item)
	}
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].record.ID < plugins[j].record.ID })
	out := make([]ContractView, 0, len(names))
	for _, name := range names {
		contract := m.cs[name]
		unique := contract.Unique()
		contract.Exclusive = &unique
		view := ContractView{
			Contract: contract, BuiltIn: contract.BuiltIn(), RoutePrefix: contract.RoutePrefix(),
			Providers: []ContractProvider{}, InputSchemas: make(map[string][]ContractInputField),
		}
		for _, route := range contract.Routes {
			method := m.cs.ProtoMethod([]string{name}, route.Proto)
			if method == nil {
				continue
			}
			required := make(map[string]bool, len(route.RequiredFields))
			for _, field := range route.RequiredFields {
				required[field] = true
			}
			fields := make([]ContractInputField, 0, method.Input().Fields().Len())
			for i := 0; i < method.Input().Fields().Len(); i++ {
				field := method.Input().Fields().Get(i)
				fields = append(fields, ContractInputField{
					Name: string(field.Name()), JSONName: field.JSONName(), Kind: field.Kind().String(),
					Repeated: field.IsList(), Map: field.IsMap(), Required: required[string(field.Name())],
				})
			}
			view.InputSchemas[route.Method+" "+route.Path] = fields
		}
		for _, item := range plugins {
			manifest := item.archive.Manifest
			if !slices.Contains(manifest.Types, name) {
				continue
			}
			view.Providers = append(view.Providers, ContractProvider{manifest.Package, manifest.Name, item.status, item.record.Enabled})
			if unique && item.active != nil && item.record.Enabled {
				view.ActiveProvider = manifest.Package
			}
		}
		out = append(out, view)
	}
	return out
}

func (m *Manager) SetContract(contract bundle.Contract) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if contract.BuiltIn() {
		return errors.New("the contract is built in")
	}
	if previous, exists := m.cs[contract.Name]; exists && contract.Exclusive == nil {
		contract.Exclusive = previous.Exclusive
	}
	unique := contract.Unique()
	contract.Exclusive = &unique
	if err := bundle.ValidateContract(contract, m.cs); err != nil {
		return err
	}
	dir := filepath.Join(m.Root, "Interface")
	if err := contract.LoadProto(dir); err != nil {
		return err
	}
	next := make(bundle.Contracts, len(m.cs)+1)
	maps.Copy(next, m.cs)
	next[contract.Name] = contract
	var owner string
	for _, provider := range m.Catalog() {
		if !slices.Contains(provider.Types, contract.Name) {
			continue
		}
		if err := bundle.Validate(provider.Manifest, next); err != nil {
			return fmt.Errorf("%s: %w", provider.Package, err)
		}
		if unique && provider.Enabled {
			if owner != "" {
				return &plugin.ContractConflict{Contract: contract.Name, Owner: owner, Candidate: provider.Package}
			}
			owner = provider.Package
		}
	}
	if err := bundle.WriteContract(dir, contract); err != nil {
		return err
	}
	m.mu.Lock()
	m.cs = next
	m.mu.Unlock()
	return nil
}

func (m *Manager) DeleteContract(name string) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.ctx.Err(); err != nil {
		return err
	}
	contract, ok := m.cs[name]
	if !ok {
		return ErrMissing
	}
	if contract.BuiltIn() {
		return errors.New("the contract is built in")
	}
	var users []string
	for _, item := range m.items {
		if manifest := item.archive.Manifest; slices.Contains(manifest.Types, name) {
			users = append(users, manifest.Package)
		}
	}
	if len(users) > 0 {
		sort.Strings(users)
		return fmt.Errorf("contract %s is declared by %s", name, strings.Join(users, ", "))
	}
	if err := os.Remove(filepath.Join(m.Root, "Interface", name+".json")); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.cs, name)
	m.mu.Unlock()
	return nil
}

func (m *Manager) blockRestore(pkg string, conflict *plugin.ContractConflict) {
	item := m.items[pkg]
	if item == nil {
		return
	}
	// Restore may encounter approvals made before contracts were exclusive.
	// Persist the losing plugin's disabled state before publishing its status.
	if err := m.store.Transaction(m.ctx, func(tx StateTx) error {
		return tx.Disable(item.record.ID)
	}); err != nil {
		m.fail(pkg, errors.Join(conflict, err))
		return
	}
	m.mu.Lock()
	item.record.Enabled = false
	item.status = "blocked"
	item.reason = conflict.Error()
	m.mu.Unlock()
	m.Log.Write(pkg, "warn", conflict.Error())
}

type contractRequestKey struct{}
type contractRequest struct {
	contract bundle.Contract
	active   *active
}

func (m *Manager) ServeContract(w http.ResponseWriter, r *http.Request) {
	prefix, relative, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/c/"), "/")
	m.mu.RLock()
	var target contractRequest
	for name, contract := range m.cs {
		if !contract.Unique() || contract.RoutePrefix() != "/c/"+prefix {
			continue
		}
		target.contract = contract
		for _, item := range m.items {
			if item.record.Enabled && item.active != nil && slices.Contains(item.archive.Manifest.Types, name) {
				target.active = item.active
				break
			}
		}
		break
	}
	m.mu.RUnlock()
	if target.contract.Name == "" {
		http.NotFound(w, r)
		return
	}
	if target.active == nil {
		http.Error(w, "contract provider offline", http.StatusServiceUnavailable)
		return
	}
	req := r.Clone(context.WithValue(r.Context(), contractRequestKey{}, target))
	req.URL.Path, req.URL.RawPath = "/"+relative, ""
	target.active.router.ServeHTTP(w, req)
}
