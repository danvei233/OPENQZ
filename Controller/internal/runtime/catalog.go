package runtime

import (
	"slices"
	"strings"

	"openqz/controller/sdk"
)

// RouteCapability and FunctionCapability are catalog read models shared by
// clients. Enabled describes the route switch; Available includes lifecycle state.
type RouteCapability struct {
	Docs      *sdk.EndpointDocs `json:"docs,omitempty"`
	Package   string            `json:"package"`
	Contract  string            `json:"contract,omitempty"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Enabled   bool              `json:"enabled"`
	Available bool              `json:"available"`
}
type FunctionCapability struct {
	Docs      *sdk.EndpointDocs `json:"docs,omitempty"`
	Package   string            `json:"package"`
	Name      string            `json:"name"`
	Input     string            `json:"input"`
	Output    string            `json:"output"`
	Available bool              `json:"available"`
	Contract  string            `json:"contract,omitempty"`
}

func (m *Manager) Routes() []RouteCapability {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []RouteCapability{}
	for _, p := range m.catalogLocked() {
		for _, r := range p.Routes {
			path := "/p/" + p.Package + r.Path
			if p.Package == Core && strings.HasPrefix(r.Path, "/api/") {
				path = r.Path
			}
			route := RouteCapability{
				Docs: r.Docs, Package: p.Package, Method: r.Method, Path: path,
				Enabled: r.Enabled, Available: p.Status == "running" && r.Enabled,
			}
			out = append(out, route)
			if m.items[p.Package].active == nil || !p.Enabled {
				continue
			}
			for _, name := range p.Types {
				contract, ok := m.cs[name]
				if !ok || !contract.Unique() || !slices.ContainsFunc(contract.Routes, func(required sdk.Route) bool {
					return required.Method == r.Method && required.Path == r.Path
				}) {
					continue
				}
				alias := route
				alias.Contract = name
				alias.Path = contract.RoutePrefix() + r.Path
				out = append(out, alias)
			}
		}
	}
	return out
}
func (m *Manager) Functions() []FunctionCapability {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []FunctionCapability{}
	for _, p := range m.catalogLocked() {
		for _, f := range p.Functions {
			out = append(out, FunctionCapability{Docs: f.Docs, Package: p.Package, Name: f.Name, Input: f.Input, Output: f.Output, Available: p.Status == "running"})
		}
	}
	return out
}
