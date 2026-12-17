package lightboat

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type candidate struct {
	node  master.Node
	host  int64
	image master.PortalImage
	name  string
	id    int64
}

func (s *Service) imageID(ctx context.Context, img master.PortalImage) (int64, error) {
	id := img.ID
	if strings.HasPrefix(id, "media-") {
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(img.OSType+":"+img.FileName)))
		var e error
		id, e = s.repo.NamedBusinessID(ctx, "lightboat-template", key)
		if e != nil {
			return 0, e
		}
	}
	n := s.ids["images"].public(id)
	if n == 0 {
		return 0, master.ErrInvalid
	}
	return n, nil
}
func (s *Service) candidates(ctx context.Context, lines map[string]row, cpu, memory int) ([]candidate, error) {
	nodes, e := s.core.Nodes(ctx)
	if e != nil {
		return nil, e
	}
	var hosts []hostcontrol.Host
	if s.hosts != nil {
		hosts, e = s.hosts.Hosts(ctx)
		if e != nil {
			return nil, e
		}
	}
	var out []candidate
	var unavailable error
	for _, n := range nodes {
		line := text(n.Options["line_id"])
		state := text(n.Options["state"])
		if lines[line] == nil || state == "0" || state == "2" {
			continue
		}
		var sources []int64
		for _, h := range hosts {
			if h.RevokedAt == nil && text(h.NodeID) == n.ID && text(h.LineID) == line && h.Platform == n.Type {
				sources = append(sources, h.ID)
			}
		}
		if n.URL != "" {
			sources = append(sources, 0)
		}
		for _, host := range sources {
			var images []master.PortalImage
			if host > 0 {
				images, e = s.core.ManagedTemplates(ctx, host, n.Type, "")
			} else {
				images, e = s.core.LineImages(ctx, line, cpu, memory)
			}
			if e != nil {
				if host == 0 {
					return nil, e
				}
				unavailable = fmt.Errorf("%w: 被控 %d 未返回镜像，请检查连接", master.ErrConflict, host)
				continue
			}
			for _, img := range images {
				id, e := s.imageID(ctx, img)
				if e != nil {
					return nil, e
				}
				name := img.Name
				if host > 0 {
					name += " · " + n.Type + " 新控制器"
				}
				out = append(out, candidate{n, host, img, name, id})
			}
		}
	}
	if len(out) == 0 && unavailable != nil {
		return nil, unavailable
	}
	return out, nil
}
func (s *Service) lines(ctx context.Context, f url.Values) (map[string]row, error) {
	var id string
	var e error
	if raw := f.Get("line_id"); raw != "" && raw != "0" {
		id, e = s.ids["lines"].lookup(raw)
		if e != nil {
			return nil, e
		}
	}
	rows, e := s.core.Resources(ctx, "lines")
	if e != nil {
		return nil, e
	}
	out := map[string]row{}
	for _, r := range rows {
		key := text(r["id"])
		if r["disabled"] != true && (id == "" || key == id) {
			out[key] = r
		}
	}
	if id != "" && out[id] == nil {
		return nil, invalid("线路已禁用或不存在")
	}
	return out, nil
}
func (s *Service) catalog(ctx context.Context, action string, f url.Values) (any, error) {
	lines, e := s.lines(ctx, f)
	if e != nil {
		return nil, e
	}
	out := []row{}
	switch action {
	case "line":
		for id, l := range lines {
			out = append(out, row{"id": s.ids["lines"].public(id), "line_name": l["name"], "area_id": s.ids["areas"].public(text(l["areaId"])), "remark": text(l["remark"]), "state": 1})
		}
	case "product":
		items, e := s.core.Resources(ctx, "products")
		if e != nil {
			return nil, e
		}
		products := map[string]row{}
		for _, p := range items {
			if line := text(p["lineId"]); p["disabled"] == true || line != "" && lines[line] == nil {
				continue
			}
			id := s.ids["products"].public(text(p["id"]))
			products[text(id)] = row{"id": id, "product_name": p["name"], "host_cpu": number(p["cpu"]), "host_ram": number(p["memoryGB"]), "host_data": number(p["dataDiskGB"]), "bandwidth": number(p["bandwidth"]), "nat_port_num": number(p["portNum"]), "price": cmp.Or(text(p["price"]), "0")}
		}
		return products, nil
	case "mirror_image":
		items, e := s.candidates(ctx, lines, 256, 2048*1024)
		if e != nil {
			return nil, e
		}
		seen := map[int64]bool{}
		for _, v := range items {
			if !seen[v.id] {
				out = append(out, row{"id": v.id, "name": v.name, "type": v.image.OSType})
				seen[v.id] = true
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(int64) < out[j]["id"].(int64) })
	return out, nil
}
func (s *Service) reinstall(ctx context.Context, i master.Instance, f url.Values) (any, error) {
	images, e := s.core.PortalImages(ctx, admin, i.ID)
	if e != nil {
		return nil, e
	}
	for _, img := range images {
		id, e := s.imageID(ctx, img)
		if e != nil {
			return nil, e
		}
		if strconv.FormatInt(id, 10) == f.Get("template_id") {
			return task(s.core.Act(ctx, admin, i.ID, master.Operation{Action: "reinstall", OS: img.FileName, OSType: img.OSType, Password: f.Get("password")}))
		}
	}
	return nil, invalid("当前主机无法使用该模板，请重新同步该线路的系统镜像并检查系统类型")
}
func (s *Service) create(ctx context.Context, f url.Values) (any, error) {
	if !master.ValidBusinessID(f.Get("line_id")) || f.Get("os") == "" || !f.Has("cpu") || !f.Has("memory") {
		return nil, invalid("开通需要 line_id、os、cpu、memory")
	}
	lines, e := s.lines(ctx, f)
	if e != nil {
		return nil, e
	}
	expiry, e := date(f.Get("expire_time"))
	if e != nil {
		return nil, e
	}
	if !expiry.After(s.core.Now()) {
		return nil, invalid("开通到期时间必须晚于当前时间")
	}
	i := master.Instance{Name: cmp.Or(f.Get("host_name"), "ecs-"+strings.ToLower(rand.Text()[:12])), ExpiresAt: &expiry, FirewallEnabled: true}
	if i.CPU, e = integer(f, "cpu", 0, 1, 256); e != nil {
		return nil, e
	}
	gb, e := integer(f, "memory", 0, 1, 2048)
	if e != nil {
		return nil, e
	}
	i.MemoryMB = gb * 1024
	if i.DiskGB, e = integer(f, "hard_disks", 0, 0, 131072); e != nil {
		return nil, e
	}
	bw, e := integer(f, "bandwidth", 0, 0, 10000000)
	if e != nil {
		return nil, e
	}
	items, e := s.candidates(ctx, lines, i.CPU, i.MemoryMB)
	if e != nil {
		return nil, e
	}
	var chosen *candidate
	for k, v := range items {
		if v.name != f.Get("os") && text(v.id) != f.Get("os") && v.image.FileName != f.Get("os") {
			continue
		}
		if chosen != nil && chosen.id != v.id {
			return nil, invalid("系统名称匹配多个镜像，请使用镜像编号")
		}
		if v.host == 0 && v.node.InstanceCount != nil {
			if max := number(v.node.Options["max_vm_number"]); max > 0 && *v.node.InstanceCount >= int64(max) {
				continue
			}
			if chosen != nil && chosen.node.InstanceCount != nil && *chosen.node.InstanceCount <= *v.node.InstanceCount {
				continue
			}
		}
		chosen = &items[k]
	}
	if chosen == nil {
		return nil, invalid("该线路无可用节点或镜像与配置不匹配，请检查节点容量并同步镜像")
	}
	l := lines[text(chosen.node.Options["line_id"])]
	i.NodeID, i.ControllerHostID, i.OS, i.OSType = chosen.node.ID, chosen.host, chosen.image.FileName, chosen.image.OSType
	if i.SnapshotLimit, e = integer(f, "snapshot", number(l["snapshotNum"]), 0, 1000); e != nil {
		return nil, e
	}
	if i.BackupLimit, e = integer(f, "backups", number(l["backupNum"]), 0, 1000); e != nil {
		return nil, e
	}
	if i.PortLimit, e = integer(f, "port_num", number(l["portNum"]), 0, 65535); e != nil {
		return nil, e
	}
	i.DomainLimit = number(l["domainNum"])
	if l["reinstallNum"] != nil {
		limit := number(l["reinstallNum"])
		i.ReinstallLimit = &limit
	}
	mode := "public"
	if i.PortLimit > 0 || chosen.node.Options["is_nat"] == true || number(chosen.node.Options["is_nat"]) == 1 {
		mode = "nat"
	}
	if chosen.host > 0 {
		if s.placement == nil {
			return nil, master.ErrConflict
		}
		i.StoragePoolID, i.NetworkID, mode, e = s.placement.BillingPlacement(ctx, chosen.host, mode)
		if e != nil {
			return nil, e
		}
	}
	i.Configuration = row{"bandwidth": bw, "is_nat": mode == "nat"}
	pwd := cmp.Or(f.Get("sys_pwd"), "Qz9!"+rand.Text()[:16])
	t, e := s.core.CreateWithNetworkAllocation(ctx, i, pwd, rand.Text(), master.NetworkAllocation{Mode: mode})
	if _, e = task(t, e); e != nil {
		return nil, e
	}
	id := s.ids["instance"].public(t.InstanceID)
	return row{"host_id": id, "id": id, "host_name": i.Name, "task_id": number(t.ID)}, nil
}
