package lightboat

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"

	"openqz/internal/master"
)

// Only legacy aliases use filenames. A managed template always has an
// explicit fingerprint; neither filename nor OS category is its identity.
func templateStem(filename string) string {
	f := strings.ToLower(filename)
	for _, suffix := range []string{"-guest.vhdx", "-guest.qcow2"} {
		if base, ok := strings.CutSuffix(f, suffix); ok {
			return base
		}
	}
	return f
}

func templateHash(osType, file string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(osType+":"+file)))
}
func templateKey(img master.PortalImage) string {
	return templateHash("systemId", strings.ToLower(img.SystemID))
}

// Before the fingerprint-only key, both template/<code> and physical
// filenames were keyed by legacy OS group, even for generic Linux images.
func formerKeys(img master.PortalImage) []string {
	code := strings.ToLower(img.SystemID)
	var keys []string
	for _, group := range []string{"windows", "debian", "centos", "ubuntu"} {
		keys = append(keys, templateHash(group, "template/"+code),
			templateHash(group, code+"-guest.vhdx"), templateHash(group, code+"-guest.qcow2"))
		if code == templateStem(img.FileName) {
			keys = append(keys, templateHash(group, img.FileName))
		}
	}
	return keys
}

func matchesPublishedKey(key string, img master.PortalImage) bool {
	if key == "" || img.SystemID == "" {
		return false
	}
	for _, old := range formerKeys(img) {
		if key == old {
			return true
		}
	}
	return key == templateKey(img)
}

func (s *Service) hostImages(ctx context.Context, i master.Instance, f url.Values) ([]candidate, error) {
	n, err := s.repo.Node(ctx, i.NodeID)
	if err != nil {
		return nil, err
	}
	if raw := f.Get("line_id"); raw != "" && raw != "0" && raw != text(s.ids["lines"].public(text(n.Options["line_id"]))) {
		return nil, invalid("主机不属于指定线路")
	}
	host, _, err := master.ControllerIDs(n, i)
	if err != nil {
		return nil, err
	}
	imgs, err := s.core.PortalImages(ctx, admin, i.ID)
	if err != nil {
		return nil, err
	}
	if host > 0 && len(imgs) == 0 {
		return nil, invalid("当前节点不支持此镜像：没有可用于当前系统类型的模板")
	}
	var items []candidate
	counts := map[string]int{}
	for _, img := range imgs {
		counts[templateKey(img)]++
	}
	for _, img := range imgs {
		if host > 0 && (counts[templateKey(img)] != 1 || !master.ValidSystemID(img.SystemID)) {
			continue
		}
		id, err := s.imageID(ctx, img)
		if err != nil {
			return nil, err
		}
		items = append(items, candidate{n, host, img, id})
	}
	return items, nil
}

func title(v candidate) string {
	return fmt.Sprintf("%s · %s [%d]", v.image.Name, strings.ToLower(v.image.SystemID), v.id)
}

func imageRows(items []candidate) []row {
	out := []row{}
	seen := map[int64]bool{}
	for _, v := range items {
		if seen[v.id] {
			continue
		}
		seen[v.id] = true
		out = append(out, row{"id": v.id, "name": v.image.Name, "type": v.image.OSType})
	}
	return out
}

// Resolve within the permitted catalog, never by searching other hosts on reinstall.
// Cached names and IDs are aliases, not additional sources of installable media.
func (s *Service) matchImages(ctx context.Context, items []candidate, raw string, byID bool) ([]candidate, error) {
	if len(items) == 0 {
		return nil, nil
	}
	raw = strings.TrimSpace(raw)
	numeric := master.ValidBusinessID(raw)
	if byID && !numeric {
		return nil, invalid("重装需要有效的模板编号 template_id")
	}
	var matches []candidate
	var key string
	if numeric {
		if internal, err := s.ids["images"].lookup(raw); err == nil {
			key, err = s.repo.BillingTemplateKey(ctx, internal)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, v := range items {
		img := v.image
		hit := text(v.id) == raw || matchesPublishedKey(key, img)
		if !byID {
			hit = hit || img.Name == raw || img.FileName == raw
			if v.host > 0 {
				hit = hit || strings.EqualFold(raw, img.Name) || strings.EqualFold(raw, img.SystemID) ||
					raw == title(v) || raw == img.Name+" · "+v.node.Type+" 新控制器"
			}
		}
		if hit {
			matches = append(matches, v)
		}
	}
	if len(matches) == 0 && items[0].host > 0 {
		// Old financial products may still send a display label or a legacy ID.
		// Only the exact file code and OS type can identify its managed counterpart.
		line := text(items[0].node.Options["line_id"])
		old, err := s.core.LineImages(ctx, line, 256, 2048*1024)
		if err != nil {
			return nil, err
		}
		var alias, group string
		for _, img := range old {
			if raw != text(s.ids["images"].public(img.ID)) && (byID || img.Name != raw) {
				continue
			}
			code := templateStem(img.FileName)
			if alias != "" && (alias != code || group != img.OSType) {
				return nil, invalid("旧系统名对应多个模板，请同步镜像后用编号开通")
			}
			alias, group = code, img.OSType
		}
		for _, v := range items {
			if alias != "" && group == v.image.OSType && strings.EqualFold(alias, v.image.SystemID) {
				matches = append(matches, v)
			}
		}
	}
	for _, v := range matches {
		if v.id != matches[0].id {
			return nil, invalid("系统名称匹配多个镜像，请重新同步镜像并使用唯一名称或镜像编号")
		}
	}
	return matches, nil
}
