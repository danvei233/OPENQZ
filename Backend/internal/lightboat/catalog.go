package lightboat

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type candidate struct {
	node  master.Node
	host  int64
	image master.PortalImage
	id    int64
}

func (s *Service) imageID(ctx context.Context, img master.PortalImage) (int64, error) {
	id := img.ID
	if strings.HasPrefix(id, "media-") {
		key := templateKey(img)
		var e error
		id, e = s.repo.BillingTemplateID(ctx, key, formerKeys(img))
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

// The plugin specifies a line, not a physical node. Determine ownership
// before looking at availability: discovery failures must never elect legacy.
// InspectLine uses exactly the same discovery and filtering as the billing API.
// Return partial observations even when the line cannot accept any new orders.
func (s *Service) InspectLine(ctx context.Context, line string) (row, error) {
	l, err := s.repo.Resource(ctx, "lines", line)
	if err != nil {
		return nil, err
	}
	report := row{}
	items, err := s.discover(ctx, map[string]row{line: l}, 256, 2048*1024, report)
	if err != nil {
		if !errors.Is(err, master.ErrConflict) {
			return nil, err
		}
		report["error"] = err.Error()
	}
	report["images"] = imageRows(items)
	return report, nil
}
func (s *Service) candidates(ctx context.Context, lines map[string]row, cpu, memory int) ([]candidate, error) {
	return s.discover(ctx, lines, cpu, memory, nil)
}
func (s *Service) discover(ctx context.Context, lines map[string]row, cpu, memory int, report row) ([]candidate, error) {
	nodes, err := s.core.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	var hosts []hostcontrol.Host
	if s.hosts != nil {
		hosts, err = s.hosts.Hosts(ctx)
	} else {
		hosts, err = s.repo.BillingHosts(ctx)
	}
	if err != nil {
		return nil, err
	}
	managed := map[string]bool{}
	byNode := map[string][]hostcontrol.Host{}
	for _, h := range hosts {
		// Enrollment can assign a default line before the resource node is selected.
		if h.RevokedAt != nil || h.NodeID <= 0 {
			continue
		}
		if h.LineID > 0 {
			managed[text(h.LineID)] = true
		}
		byNode[text(h.NodeID)] = append(byNode[text(h.NodeID)], h)
	}
	for _, n := range nodes {
		if len(byNode[n.ID]) > 0 {
			managed[text(n.Options["line_id"])] = true
		}
	}
	for line, l := range lines {
		switch text(l["controllerPolicy"]) {
		case "managed":
			managed[line] = true
		case "legacy":
			managed[line] = false
		case "", "auto":
		default:
			return nil, invalid("线路控制器策略无效")
		}
		if report != nil {
			report["managed"] = managed[line]
		}
	}
	expected := map[string]int{}
	for _, h := range hosts {
		if h.RevokedAt == nil && h.NodeID > 0 {
			expected[text(h.LineID)]++
		}
	}

	type source struct {
		name   string
		node   master.Node
		host   int64
		images []master.PortalImage
		err    error
	}
	var sources []source
	legacy := map[string][]master.PortalImage{}
	for _, n := range nodes {
		line, state := text(n.Options["line_id"]), text(n.Options["state"])
		if lines[line] == nil || state == "0" || state == "2" {
			continue
		}
		if len(byNode[n.ID]) > 1 {
			return nil, fmt.Errorf("%w: 资源节点 %s 重复绑定多个新控制器，请先解除多余绑定", master.ErrConflict, n.Name)
		}
		if managed[line] {
			for _, h := range byNode[n.ID] {
				if text(h.LineID) == line && h.Platform == n.Type && s.hosts != nil && s.placement != nil {
					sources = append(sources, source{node: n, host: h.ID, name: h.Name})
				}
			}
		} else if n.URL != "" {
			if _, ok := legacy[line]; !ok {
				legacy[line], err = s.core.LineImages(ctx, line, cpu, memory)
				if err != nil {
					return nil, err
				}
			}
			sources = append(sources, source{node: n, images: legacy[line]})
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for k := range sources {
		v := &sources[k]
		if v.host == 0 {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			v.images, v.err = s.core.ManagedTemplates(ctx, v.host, v.node.Type)
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []candidate
	ready := map[string]bool{}
	failures := map[string]string{}
	ids := map[string]int64{}
	var diagnostics []row
	shared := map[string]map[int64]int{}
	for _, v := range sources {
		line := text(v.node.Options["line_id"])
		var entry row
		if report != nil {
			entry = row{"node": v.node.Name, "nodeId": v.node.ID, "hostId": v.host, "platform": v.node.Type, "name": v.name, "images": []row{}}
			diagnostics = append(diagnostics, entry)
		}
		counts := map[string]int{}
		for _, img := range v.images {
			counts[templateKey(img)]++
		}
		var media []row
		if v.err != nil {
			failures[line] = fmt.Sprintf("被控 %d 未返回镜像，请检查连接", v.host)
		} else if len(v.images) == 0 {
			failures[line] = "节点没有可用模板"
		}
		for _, img := range v.images {
			key := "legacy:" + img.ID
			if v.host > 0 {
				key = templateKey(img)
				if counts[key] != 1 || !master.ValidSystemID(img.SystemID) {
					failures[line] = fmt.Sprintf("被控 %d 上的系统标识无效或重复，请检查 %s", v.host, img.FileName)
					if entry != nil {
						media = append(media, row{"file": img.FileName, "systemId": img.SystemID, "error": "系统标识无效或重复"})
					}
					continue
				}
			}
			if _, ok := ids[key]; !ok {
				ids[key], err = s.imageID(ctx, img)
				if err != nil {
					return nil, err
				}
			}
			id := ids[key]
			if entry != nil {
				media = append(media, row{"file": img.FileName, "systemId": img.SystemID, "displayName": img.Name, "id": id, "type": img.OSType, "explicit": img.SystemID != ""})
			}
			if shared[line] == nil {
				shared[line] = map[int64]int{}
			}
			shared[line][id]++
			out = append(out, candidate{v.node, v.host, img, id})
		}
		if entry != nil {
			entry["images"] = media
			if len(v.images) == 0 {
				entry["error"] = failures[line]
			}
		}
	}
	if report != nil {
		report["nodes"] = diagnostics
	}
	kept := out[:0]
	for _, v := range out {
		line := text(v.node.Options["line_id"])
		if v.host > 0 && text(lines[line]["imagePolicy"]) == "intersection" && shared[line][v.id] != expected[line] {
			if failures[line] == "" {
				failures[line] = "没有所有绑定节点都支持的模板，请检查离线节点和系统标识"
			}
			continue
		}
		ready[line] = true
		kept = append(kept, v)
	}
	out = kept
	for line := range lines {
		if managed[line] && !ready[line] {
			return nil, fmt.Errorf("%w: 线路 %d 新控制器不可用：%s", master.ErrConflict, s.ids["lines"].public(line), cmp.Or(failures[line], "请检查控制器是否启用，以及物理节点、线路和虚拟化平台的绑定"))
		}
	}
	return out, nil
}
func (s *Service) place(ctx context.Context, i *master.Instance, items []candidate, policy string, ipCount int) (string, error) {
	legacy, managed, err := s.repo.BillingLoads(ctx)
	if err != nil {
		return "", err
	}
	load := func(v candidate) int64 { return legacy[v.node.ID] + managed[v.host] }
	scores := map[int64]float64{}
	for _, v := range items {
		if v.host > 0 {
			if score, ok := s.placement.BillingHeadroom(ctx, v.host, i.CPU, i.MemoryMB); ok {
				if score < 0 {
					scores[v.host] = -1
				} else {
					scores[v.host] = score + 1
				}
			}
		}
	}
	sort.SliceStable(items, func(a, b int) bool {
		if policy != "count" && scores[items[a].host] != scores[items[b].host] {
			return scores[items[a].host] > scores[items[b].host]
		}
		return load(items[a]) < load(items[b])
	})
	var reason error
	for _, v := range items {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if limit := number(v.node.Options["max_vm_number"]); limit > 0 && load(v) >= int64(limit) {
			continue
		}
		if scores[v.host] < 0 {
			reason = fmt.Errorf("%w: 被控 %d 可用内存不足，本次需要 %d MiB", master.ErrConflict, v.host, i.MemoryMB)
			continue
		}
		mode := "public"
		if ipCount == 0 || ipCount < 0 && (i.PortLimit > 0 || v.node.Options["is_nat"] == true || number(v.node.Options["is_nat"]) == 1) {
			mode = "nat"
		}
		if v.host > 0 {
			if ipCount > 1 {
				reason = fmt.Errorf("%w: 新控制器开通时只支持一个公网 IP，本次请求 %d 个", master.ErrConflict, ipCount)
				continue
			}
			pool, network, role, e := s.placement.BillingPlacement(ctx, v.host, mode)
			if e != nil {
				reason = e
				continue
			}
			if ipCount >= 0 && role != mode {
				reason = fmt.Errorf("%w: 被控 %d 的网络与请求不符（ipnum=0 为 NAT，正数为公网 IP）", master.ErrConflict, v.host)
				continue
			}
			stock, e := s.core.ManagedCandidates(ctx, v.node.ID, v.host, network)
			if e != nil {
				reason = e
				continue
			}
			if role == "nat" && stock.NATAvailable == 0 || role == "public" && stock.PublicAvailable == 0 {
				reason = fmt.Errorf("%w: 被控 %d 的 %s 网络无可用 IP", master.ErrConflict, v.host, role)
				continue
			}
			i.StoragePoolID, i.NetworkID, mode = pool, network, role
		}
		i.NodeID, i.ControllerHostID, i.OS, i.OSType = v.node.ID, v.host, v.image.FileName, v.image.OSType
		return mode, nil
	}
	if reason != nil {
		return "", fmt.Errorf("新控制器无法开通：%w", reason)
	}
	return "", fmt.Errorf("%w: 该镜像的可用节点均已达到实例数上限", master.ErrConflict)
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
	case "area", "line":
		areas, err := s.core.Resources(ctx, "areas")
		if err != nil {
			return nil, err
		}
		// Use the current catalog name, not the copy stored at migration time.
		byID := make(map[string]row, len(areas))
		for _, area := range areas {
			byID[text(area["id"])] = area
		}
		for id, l := range lines {
			key := text(l["areaId"])
			area := byID[key]
			areaID := s.ids["areas"].public(key)
			if action == "area" {
				if area == nil || areaID == 0 {
					continue
				}
				state := 1
				if area["disabled"] == true {
					state = 2
				}
				out = append(out, row{"id": areaID, "area_name": area["name"], "state": state})
				delete(byID, key)
				continue
			}
			out = append(out, row{
				"id": s.ids["lines"].public(id), "line_name": l["name"], "state": 1,
				"area_id": areaID, "area_name": text(area["name"]), "remark": text(l["remark"]),
				"snapshot_num": number(l["snapshotNum"]), "backup_num": number(l["backupNum"]),
				"reinstall_num": number(l["reinstallNum"]), "port_num": number(l["portNum"]), "domain_num": number(l["domainNum"]),
			})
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
			price, ok := master.ProductPrice(p["price"])
			if !ok || price == "0.00" {
				continue
			}
			id := s.ids["products"].public(text(p["id"]))
			isNAT := 0
			if p["isNat"] == true {
				isNAT = 1
			}
			products[text(id)] = row{
				"id": id, "product_name": p["name"], "price": price, "isshow": 1,
				"host_cpu": number(p["cpu"]), "host_ram": number(p["memoryGB"]), "host_data": number(p["dataDiskGB"]),
				"bandwidth": number(p["bandwidth"]), "traffic": number(p["trafficGB"]), "ipnum": number(p["ipNum"]),
				"is_nat": isNAT, "nat_port_num": number(p["portNum"]), "nat_domain_num": number(p["domainNum"]),
				"snapshot_num": number(p["snapshotNum"]), "backup_num": number(p["backupNum"]),
				"gpu_resolution": number(p["gpuResolution"]), "gpu_capacity": number(p["gpuCapacity"]),
				"sort": number(p["sort"]), "remark": text(p["remark"]),
			}
		}
		return products, nil
	case "mirror_image":
		var items []candidate
		if f.Get("host_id") != "" || f.Get("hostid") != "" {
			i, err := s.Instance(ctx, f)
			if err != nil {
				return nil, err
			}
			items, e = s.hostImages(ctx, i, f)
		} else {
			items, e = s.candidates(ctx, lines, 256, 2048*1024)
		}
		if e != nil {
			return nil, e
		}
		out = imageRows(items)
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(int64) < out[j]["id"].(int64) })
	return out, nil
}
func (s *Service) reinstall(ctx context.Context, i master.Instance, f url.Values) (any, error) {
	items, e := s.hostImages(ctx, i, f)
	if e != nil {
		return nil, e
	}
	matches, e := s.matchImages(ctx, items, f.Get("template_id"), true)
	if e != nil {
		return nil, e
	}
	if len(matches) != 1 {
		return nil, invalid("当前节点不支持此镜像，请在主机控制台查看可重装的系统")
	}
	img := matches[0].image
	return task(s.core.Act(ctx, admin, i.ID, master.Operation{Action: "reinstall", OS: img.FileName, OSType: img.OSType, Password: f.Get("password")}))
}

// Accept quota names from the line/product catalog as well as the original
// create_host fields. Absence inherits the line; zero is an explicit limit.
func normalizeCreateQuotas(f url.Values) error {
	for _, pair := range [][2]string{{"snapshot", "snapshot_num"}, {"backups", "backup_num"}, {"port_num", "nat_port_num"}} {
		name, alias := pair[0], pair[1]
		if !f.Has(alias) {
			continue
		}
		if f.Has(name) && f.Get(name) != f.Get(alias) {
			return invalid(name + " 与 " + alias + " 的额度不一致")
		}
		f.Set(name, f.Get(alias))
		f.Del(alias)
	}
	return nil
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
	matches, e := s.matchImages(ctx, items, f.Get("os"), false)
	if e != nil {
		return nil, e
	}
	if len(matches) == 0 {
		if len(items) > 0 && items[0].host > 0 {
			return nil, invalid("该线路在线的新控制器没有匹配的 Guest 模板，请检查被控连接和模板名称并重新同步镜像")
		}
		return nil, invalid("该线路无可用节点或镜像与配置不匹配，请检查节点容量并同步镜像")
	}
	l := lines[text(matches[0].node.Options["line_id"])]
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
	// Whmcs.php uses the line default for an empty/zero max_reinstall_num.
	for _, key := range []string{"max_reinstall_num", "os_size", "ipnum"} {
		if f.Get(key) == "" {
			f.Del(key)
		}
	}
	limit, e := integer(f, "max_reinstall_num", 0, 0, 1000)
	if e != nil {
		return nil, e
	}
	if limit > 0 {
		i.ReinstallLimit = &limit
	}
	osSize, e := integer(f, "os_size", 0, 0, 131072)
	if e != nil {
		return nil, e
	}
	// Missing ipnum preserves the OpenQZ network auto-selection for callers
	// that never sent this field. An explicit zero selects a shared address.
	ipCount, e := integer(f, "ipnum", -1, 0, 4096)
	if e != nil {
		return nil, e
	}
	lineID, _ := strconv.ParseUint(f.Get("line_id"), 10, 64)
	lock := &s.orders[lineID%uint64(len(s.orders))]
	lock.Lock()
	defer lock.Unlock()
	pwd := cmp.Or(f.Get("sys_pwd"), "Qz9!"+rand.Text()[:16])
	var t master.Task
	for {
		mode, err := s.place(ctx, &i, matches, text(l["schedulePolicy"]), ipCount)
		if err != nil {
			return nil, err
		}
		i.Configuration = row{"bandwidth": bw, "is_nat": mode == "nat"}
		if osSize > 0 {
			i.Configuration["os_size"] = osSize
		}
		allocation := master.NetworkAllocation{Mode: mode}
		if ipCount > 0 && i.ControllerHostID == 0 {
			allocation.PublicIPCount = &ipCount
		}
		t, e = s.core.CreateWithNetworkAllocation(ctx, i, pwd, rand.Text(), allocation)
		// A live check can disqualify a host after the last probe. Never
		// replay a dispatched order or switch from managed to legacy.
		if t.ID != "" || i.ControllerHostID == 0 || !errors.Is(e, master.ErrStartupMemoryShortage) {
			break
		}
		matches = slices.DeleteFunc(matches, func(v candidate) bool { return v.host == 0 || v.host == i.ControllerHostID })
		if len(matches) == 0 {
			break
		}
	}
	receipt, err := task(t, e)
	if err != nil {
		if fields, ok := receipt.(row); ok {
			id := s.ids["instance"].public(t.InstanceID)
			fields["id"], fields["host_id"], fields["host_name"] = id, id, i.Name
		}
		return receipt, err
	}
	id := s.ids["instance"].public(t.InstanceID)
	return row{"host_id": id, "id": id, "host_name": i.Name, "task_id": number(t.ID), "state": t.State}, nil
}
