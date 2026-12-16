package sdk

import (
	"context"
	"openqz/controller/pluginmodel"
)

type EndpointDocs = pluginmodel.EndpointDocs
type EndpointExample = pluginmodel.EndpointExample
type ConfigField = pluginmodel.ConfigField
type ConfigOption = pluginmodel.ConfigOption
type WebPage = pluginmodel.WebPage
type SidebarEntry = pluginmodel.SidebarEntry

// DeclaredWebPages returns the current page declarations, including the legacy single page.
func (m Manifest) DeclaredWebPages() []WebPage {
	if m.Web != nil {
		return []WebPage{*m.Web}
	}
	return m.WebPages
}

// WebPageByID resolves the exact page for a render or page-scoped call.
func (m Manifest) WebPageByID(id string) (WebPage, bool) {
	for _, page := range m.DeclaredWebPages() {
		if page.ID == id {
			return page, true
		}
	}
	return WebPage{}, false
}

// SetLogo submits binary PNG, JPEG or GIF during Setup. The manifest must
// declare a logo. The host publishes it after checking the plugin registration.
func (a *App) SetLogo(ctx context.Context, data []byte) error {
	return remote(ctx, "logo", data, nil)
}
