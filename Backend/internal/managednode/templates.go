package managednode

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"openqz/internal/master"
)

func (c *Client) ManagedImages(ctx context.Context, host int64, platform string) ([]master.PortalImage, error) {
	items, err := c.media(ctx, host, false)
	if err != nil {
		return nil, err
	}
	return hostTemplates(items, platform), nil
}

// Apply identical checks when listing and when resolving a queued operation.
// File names remain provider handles, while system IDs identify templates.
func registeredMedia(items []mediaItem, kind, platform string) []mediaItem {
	names, codes := map[string]int{}, map[string]int{}
	for _, item := range items {
		if item.Kind == kind {
			names[strings.ToLower(item.Name)]++
		}
		if item.Kind == "image" || item.Kind == "iso" {
			codes[strings.ToLower(item.SystemID)]++
		}
	}
	out := make([]mediaItem, 0, len(items))
	for _, m := range items {
		if m.Kind != kind || m.ID <= 0 || m.Name == "" || names[strings.ToLower(m.Name)] != 1 ||
			!master.ValidSystemID(m.SystemID) || codes[strings.ToLower(m.SystemID)] != 1 ||
			strings.TrimSpace(m.DisplayName) == "" || strings.IndexFunc(m.DisplayName, unicode.IsControl) >= 0 ||
			(m.OSFrom != "" && m.OSFrom != "meta") {
			continue
		}
		osType, _ := master.ManagedImageType(m.GuestOS, m.OSType)
		if kind == "image" {
			if !master.ManagedTemplate(platform, m.Name) || m.VirtualSize == 0 || (m.Generation != 1 && m.Generation != 2) || osType == "" {
				continue
			}
		} else if osType == "" && !(m.GuestOS == "other" && (m.OSType == "" || m.OSType == "other")) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func selectedTemplate(items []mediaItem, platform string, instance master.Instance, op master.Operation) (mediaItem, bool) {
	for _, m := range registeredMedia(items, "image", platform) {
		if (m.GuestOS == "windows") != (op.OSType == "windows") {
			continue
		}
		if m.Name == op.OS {
			// Reinstalls must still match the published OS group after a catalog refresh.
			osType, _ := master.ManagedImageType(m.GuestOS, m.OSType)
			if op.Action == "reinstall" && osType != op.OSType {
				continue
			}
			return m, true
		}
		if op.OS == instance.OS && instance.MatchesManagedTemplate(platform, m.Name, m.SystemID) {
			return m, true
		}
	}
	return mediaItem{}, false
}

func hostTemplates(items []mediaItem, platform string) []master.PortalImage {
	out := make([]master.PortalImage, 0, len(items))
	for _, m := range registeredMedia(items, "image", platform) {
		osType, family := master.ManagedImageType(m.GuestOS, m.OSType)
		out = append(out, master.PortalImage{ID: "media-" + strconv.FormatInt(m.ID, 10), SystemID: m.SystemID, Name: m.DisplayName, FileName: m.Name, OSType: osType, Family: family})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
