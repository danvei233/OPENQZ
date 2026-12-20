package managednode

import (
	"context"
	"openqz/internal/master"
	"sort"
	"strconv"
	"strings"
)

func (c *Client) ManagedImages(ctx context.Context, host int64, platform string) ([]master.PortalImage, error) {
	items, err := c.media(ctx, host, false)
	if err != nil {
		return nil, err
	}
	return hostTemplates(items, platform), nil
}
func hostTemplates(items []mediaItem, platform string) []master.PortalImage {
	counts := map[string]int{}
	for _, m := range items {
		if m.Kind == "image" {
			counts[strings.ToLower(m.Name)]++
		}
	}
	out := make([]master.PortalImage, 0, len(items))
	for _, m := range items {
		key := strings.ToLower(m.Name)
		if m.Kind != "image" || m.ID <= 0 || m.VirtualSize == 0 || m.Generation <= 0 || counts[key] != 1 || !master.ManagedTemplate(platform, key) {
			continue
		}
		if m.GuestOS != "linux" && m.GuestOS != "windows" {
			continue
		}
		label := m.Name
		if m.SystemID != "" {
			label = m.SystemID
		}
		name, osType, family := master.ManagedImageDetails(label, m.GuestOS)
		out = append(out, master.PortalImage{ID: "media-" + strconv.FormatInt(m.ID, 10), SystemID: m.SystemID, Name: name, FileName: m.Name, OSType: osType, Family: family})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
