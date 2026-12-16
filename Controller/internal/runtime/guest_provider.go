package runtime

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"openqz/controller/internal/guestservice"
	"openqz/controller/sdk"
	hostv1 "openqz/controller/sdk/host/v1"
)

//go:embed guest_provider.mjs
var guestProviderPage []byte

const guestProviderPackage = "com.openqz.guest-service"

type guestProvider struct {
	manager *Manager
	service *guestservice.Service
}

func (m *Manager) registerGuestProvider(service *guestservice.Service) error {
	functions := make([]sdk.Function, 0, len(m.cs[string(hostv1.CapGuest)].Functions)+1)
	for _, name := range m.cs[string(hostv1.CapGuest)].Functions {
		functions = append(functions, sdk.Function{Name: name})
	}
	functions = append(functions, sdk.Function{Name: "connections"})
	manifest := sdk.Manifest{
		Package: guestProviderPackage, Name: "GuestService", Version: "1.0.0",
		Author: "OpenQZ", Description: "来宾连接池、授权执行、终端和文件通道。",
		Types: []string{"plugin", string(hostv1.CapGuest)}, Functions: functions,
		WebPages: []sdk.WebPage{{ID: "guest-service", Title: "GuestService", Entry: "page.mjs", Module: "./GuestService", Calls: []string{"connections"}}},
		Sidebar:  []sdk.SidebarEntry{{Page: "guest-service", Label: "GuestService"}},
	}
	return m.RegisterBuiltin(manifest, map[string][]byte{"page.mjs": guestProviderPage}, &guestProvider{manager: m, service: service})
}

func (p *guestProvider) HTTP(context.Context, sdk.Request) (sdk.Response, error) {
	return sdk.Response{Status: 404}, nil
}

func (p *guestProvider) Close() error { return nil }
func (p *guestProvider) Wait() error  { return nil }

func (p *guestProvider) Call(ctx context.Context, name string, body json.RawMessage) (json.RawMessage, error) {
	if name == "connections" {
		if p.service == nil {
			return nil, errors.New("GuestService is unavailable")
		}
		return json.Marshal(p.service.Snapshot())
	}
	result, err := p.manager.guestCallback(ctx, guestProviderPackage, body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
