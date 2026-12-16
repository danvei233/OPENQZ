package legacyqz

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"openqz/internal/master"
)

type Resource struct {
	Kind      string
	ID        string
	Data      map[string]any
	CreatedAt *time.Time
	UpdatedAt *time.Time
}

var resourceLegacyImageFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,159}$`)
var legacyRecoveryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func resourceLegacyNumber(raw string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0
	}
	return n
}

func resourceLegacyInt(raw string) int {
	return int(resourceLegacyNumber(raw))
}

func resourceLegacyFirst(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func resourceLegacyRows(tables map[string][]map[string]string, table string) []map[string]string {
	rows := slices.Clone(tables[table])
	slices.SortStableFunc(rows, func(a, b map[string]string) int {
		aa, aerr := strconv.ParseUint(a["id"], 10, 64)
		bb, berr := strconv.ParseUint(b["id"], 10, 64)
		if aerr == nil && berr == nil {
			switch {
			case aa < bb:
				return -1
			case aa > bb:
				return 1
			}
		}
		return strings.Compare(a["id"], b["id"])
	})
	return rows
}

func legacyImageResource(row map[string]string) map[string]any {
	name := resourceLegacyFirst(row["os_name"], row["file_name"])
	fileName := strings.TrimSpace(row["file_name"])
	osType := map[string]string{"1": "windows", "2": "centos", "3": "ubuntu", "4": "debian"}[row["os_type"]]
	if osType == "" {
		osType = strings.ToLower(strings.TrimSpace(row["os_type"]))
	}
	return map[string]any{
		"name": name, "fileName": fileName, "osType": osType, "sort": resourceLegacyInt(row["sort"]),
		"limitCpu": resourceLegacyInt(row["limit_cpu"]), "limitMemory": resourceLegacyNumber(row["limit_memory"]),
		"remark": row["remark"], "disabled": !resourceLegacyImageFile.MatchString(fileName) ||
			!slices.Contains([]string{"windows", "centos", "ubuntu", "debian"}, osType),
	}
}

func legacyImageSame(a, b map[string]any) bool {
	for _, key := range []string{"name", "fileName", "osType", "sort", "limitCpu", "limitMemory", "disabled"} {
		if a[key] != b[key] {
			return false
		}
	}
	return true
}

func buildResources(tables map[string][]map[string]string, report *Report, instances []master.Instance) ([]Resource, error) {
	var results []Resource
	identities := map[string]bool{}
	emit := func(kind, idKind string, row map[string]string, data map[string]any) bool {
		name, _ := data["name"].(string)
		if strings.HasSuffix(kind, "-ips") {
			name, _ = data["ip"].(string)
		}
		identity := kind + "/" + strings.ToLower(strings.TrimSpace(name))
		if row["id"] == "" || name == "" || len(name) > 255 {
			report.Warnf("resource %s row %s has no valid identifier; preserved in source archive", kind, row["id"])
			return false
		}
		if identities[identity] {
			report.Warnf("resource %s row %s has a duplicate identity; preserved in source archive", kind, row["id"])
			return false
		}
		identities[identity] = true
		results = append(results, Resource{Kind: kind, ID: ID(idKind, row["id"]), Data: data,
			CreatedAt: legacyDate(row["create_time"]), UpdatedAt: legacyDate(row["update_time"])})
		return true
	}

	areas, pools := map[string]string{}, map[string]string{}
	for _, base := range []struct {
		table, kind, name string
		ids               map[string]string
	}{
		{"servers_area", "areas", "area_name", areas},
		{"servers_ip_pool", "ip-pools", "pool_name", pools},
	} {
		for _, row := range resourceLegacyRows(tables, base.table) {
			name := strings.TrimSpace(row[base.name])
			data := map[string]any{"name": name, "remark": row["remark"]}
			if base.kind == "areas" {
				data["disabled"] = row["state"] == "2"
			}
			if emit(base.kind, base.kind, row, data) {
				base.ids[row["id"]] = name
			}
		}
	}

	lines, lineNames := map[string]map[string]any{}, map[string]string{}
	for _, row := range resourceLegacyRows(tables, "servers_line") {
		data := map[string]any{
			"name": strings.TrimSpace(row["line_name"]), "remark": row["remark"], "disabled": row["state"] == "2" || row["line_type"] == "2",
			"snapshotNum": resourceLegacyInt(row["snapshot_num"]), "backupNum": resourceLegacyInt(row["backup_num"]),
			"reinstallNum": resourceLegacyInt(row["reinstall_num"]), "portNum": resourceLegacyInt(row["port_num"]),
			"domainNum": resourceLegacyInt(row["domain_num"]), "imageIds": []string{},
		}
		if name := areas[row["area_id"]]; name != "" {
			data["areaId"], data["areaName"] = ID("areas", row["area_id"]), name
		} else if row["area_id"] != "" && row["area_id"] != "0" {
			report.Warnf("legacy line %s refers to missing area %s", row["id"], row["area_id"])
		}
		if emit("lines", "lines", row, data) {
			lines[row["id"]], lineNames[row["id"]] = data, data["name"].(string)
		}
	}

	imageData := map[string]map[string]any{}
	for _, row := range resourceLegacyRows(tables, "servers_image_config") {
		data := legacyImageResource(row)
		if data["disabled"] == true {
			report.Warnf("legacy image configuration %s is visible but disabled because its file name or OS type is unsupported", row["id"])
		}
		if emit("images", "images", row, data) {
			imageData[row["id"]] = data
		}
	}
	for _, row := range resourceLegacyRows(tables, "servers_image_line") {
		line := lines[row["line_id"]]
		if line == nil {
			report.Warnf("legacy line image %s refers to missing line %s; preserved in source archive", row["id"], row["line_id"])
			continue
		}
		image := legacyImageResource(row)
		base := imageData[row["config_id"]]
		imageID := ""
		switch {
		case base != nil && legacyImageSame(base, image):
			imageID = ID("images", row["config_id"])
		default:
			image["name"] = fmt.Sprintf("%s（线路 %s / %s）", image["name"], row["line_id"], row["id"])
			if emit("images", "legacy-line-image", row, image) {
				imageID = ID("legacy-line-image", row["id"])
			}
		}
		ids := line["imageIds"].([]string)
		if imageID != "" && !slices.Contains(ids, imageID) {
			line["imageIds"] = append(ids, imageID)
		}
	}

	for _, row := range resourceLegacyRows(tables, "product") {
		if row["metal"] == "1" || row["is_delete"] == "1" {
			continue
		}
		data := legacyProductResource(row, false)
		emit("products", "products", row, data)
	}
	for _, row := range resourceLegacyRows(tables, "servers_line_setting") {
		if row["state"] == "-1" {
			continue
		}
		data := legacyProductResource(row, true)
		if line := lineNames[row["line_id"]]; line != "" {
			data["lineId"] = ID("lines", row["line_id"])
		}
		if identities["products/"+strings.ToLower(data["name"].(string))] {
			data["name"] = fmt.Sprintf("%s（线路 %s / %s）", data["name"], row["line_id"], row["id"])
		}
		emit("products", "legacy-line-product", row, data)
	}

	hosts := map[string]*master.Instance{}
	hostIPs := map[string]map[string]*master.Instance{"public-ips": {}, "private-ips": {}, "nat-ips": {}}
	indexOwner := func(kind string, rawIP any, host *master.Instance) {
		raw, _ := rawIP.(string)
		ip := legacyIP(raw)
		if ip == "" {
			return
		}
		prior, exists := hostIPs[kind][ip]
		if exists && (prior == nil || prior.ID != host.ID) {
			hostIPs[kind][ip] = nil
		} else if !exists {
			hostIPs[kind][ip] = host
		}
	}
	for index := range instances {
		host := &instances[index]
		hosts[strings.ToLower(host.Name)] = host
		kind := "public-ips"
		if host.Network["is_nat"] == true {
			kind = "nat-ips"
		}
		primary, _ := host.Network["eth1"].(map[string]any)
		private, _ := host.Network["eth2"].(map[string]any)
		indexOwner(kind, primary["ip"], host)
		indexOwner("private-ips", private["ip"], host)
		attachments, _ := primary["attachip"].([]any)
		for _, item := range attachments {
			entry, _ := item.(map[string]any)
			indexOwner(kind, entry["ip"], host)
		}
	}
	for _, index := range []struct{ table, kind string }{
		{"servers_ipv4", "public-ips"}, {"servers_ipv4_private", "private-ips"}, {"servers_ipv4_nat", "nat-ips"},
	} {
		// Prefer a reserved legacy row if duplicate catalogue rows exist. Never
		// return a potentially live address to the free pool during conversion.
		rows := resourceLegacyRows(tables, index.table)
		slices.SortStableFunc(rows, func(a, b map[string]string) int {
			aUsed := a["state"] == "2" || strings.TrimSpace(a["v_name"]) != ""
			bUsed := b["state"] == "2" || strings.TrimSpace(b["v_name"]) != ""
			switch {
			case aUsed == bUsed:
				return 0
			case aUsed:
				return -1
			default:
				return 1
			}
		})
		for _, row := range rows {
			ip := legacyIP(row["ip"])
			if ip == "" {
				report.Warnf("legacy %s row %s has an invalid address; preserved in source archive", index.kind, row["id"])
				continue
			}
			if index.kind == "nat-ips" && !master.ValidNATAddress(ip) {
				report.Warnf("legacy %s row %s is outside %s; preserved in source archive", index.kind, row["id"], master.NATNetworkCIDR)
				continue
			}
			named := strings.TrimSpace(row["v_name"])
			owner := hosts[strings.ToLower(named)]
			byIP, matched := hostIPs[index.kind][ip]
			if matched {
				if byIP == nil || (owner != nil && owner.ID != byIP.ID) {
					report.Warnf("legacy %s row %s has conflicting live ownership; address kept reserved", index.kind, row["id"])
					owner = nil
				} else {
					owner = byIP
				}
			}
			used := row["state"] == "2" || named != "" || matched
			data := map[string]any{"ip": ip, "netmask": strings.TrimSpace(row["netmask"]), "gateway": strings.TrimSpace(row["gateway"]),
				"mac": strings.TrimSpace(row["mac"]), "remark": row["remark"], "used": used}
			if sourceID, err := strconv.ParseUint(row["id"], 10, 53); err == nil && sourceID > 0 {
				data["_legacy_ip_order"] = sourceID
			}
			if alias := legacyIP(row["bind_ip"]); alias != "" {
				data["bindIp"] = alias
			}
			if pool := pools[row["ip_pool_id"]]; pool != "" {
				data["poolId"], data["poolName"] = ID("ip-pools", row["ip_pool_id"]), pool
			} else if row["ip_pool_id"] != "" && row["ip_pool_id"] != "0" {
				report.Warnf("legacy %s row %s refers to absent IP pool %s", index.kind, row["id"], row["ip_pool_id"])
			}
			if owner != nil {
				data["instanceId"], data["instanceName"] = owner.ID, owner.Name
			} else if used && !matched {
				report.Warnf("legacy %s row %s belongs to an unresolved host; address kept reserved", index.kind, row["id"])
			}
			emit(index.kind, index.kind, row, data)
		}
	}
	return results, nil
}

func legacyProductResource(row map[string]string, isLine bool) map[string]any {
	data := map[string]any{
		"name": strings.TrimSpace(row["product_name"]), "remark": row["remark"], "cpu": resourceLegacyInt(row["host_cpu"]),
		"memoryGB": resourceLegacyNumber(row["host_ram"]), "dataDiskGB": resourceLegacyInt(row["host_data"]),
		"cpuLimit": 100, "bandwidth": resourceLegacyInt(row["bandwidth"]), "trafficGB": resourceLegacyInt(row["traffic"]),
		"gpuCapacity": resourceLegacyInt(row["gpu_capacity"]), "gpuResolution": resourceLegacyInt(row["gpu_resolution"]),
		"backupNum": resourceLegacyInt(row["backup_num"]), "snapshotNum": resourceLegacyInt(row["snapshot_num"]),
		"ipNum": resourceLegacyInt(row["ipnum"]), "portNum": resourceLegacyInt(row["nat_port_num"]), "domainNum": resourceLegacyInt(row["nat_domain_num"]),
		"isNat": row["is_nat"] == "1", "price": resourceLegacyNumber(row["price"]), "sort": resourceLegacyInt(row["sort"]),
		"disabled": row["isshow"] == "0",
	}
	if isLine {
		data["name"] = strings.TrimSpace(row["name"])
		data["cpu"], data["memoryGB"], data["dataDiskGB"], data["ipNum"] = resourceLegacyInt(row["cpu"]), resourceLegacyNumber(row["memory"]), resourceLegacyInt(row["hard_disks"]), resourceLegacyInt(row["ip"])
		data["disabled"] = row["state"] == "2"
	}
	if data["cpu"].(int) <= 0 || data["memoryGB"].(float64) <= 0 {
		data["disabled"] = true
	}
	return data
}

func buildAncillary(tables map[string][]map[string]string, report *Report, nodes []master.Node, instances []master.Instance) ([]master.RecoveryPoint, []master.InstanceNetworkRule, error) {
	byID := map[string]master.Instance{}
	byNode := map[string]master.Node{}
	moved := map[string][]*time.Time{}
	for _, row := range tables["task"] {
		if row["command"] == "migrate_vps" && row["state"] == "2" && row["param2"] != "" {
			id := ID("instance", row["param2"])
			finished := legacyDate(resourceLegacyFirst(row["end_time"], row["update_time"], row["create_time"]))
			moved[id] = append(moved[id], finished)
		}
	}
	for _, instance := range instances {
		byID[instance.ID] = instance
	}
	for _, node := range nodes {
		byNode[node.ID] = node
	}
	var points []master.RecoveryPoint
	for _, src := range []struct{ table, kind string }{{"snapshot_vps", "snapshot"}, {"backup_vps", "backup"}} {
		for _, row := range resourceLegacyRows(tables, src.table) {
			instance, ok := byID[ID("instance", row["host_id"])]
			node, validNode := byNode[instance.NodeID]
			if !ok || !validNode || (row["host_name"] != "" && row["host_name"] != instance.Name) {
				report.Warnf("legacy %s row %s has no matching imported host; preserved in source archive", src.kind, row["id"])
				continue
			}
			name := strings.TrimSpace(row["name"])
			created := legacyDate(row["create_time"])
			point := master.RecoveryPoint{
				ID: ID(src.kind, row["id"]), InstanceID: instance.ID, Kind: src.kind, Name: name,
				State: "unverified", SourceNodeID: node.ID, SourceNodeName: node.Name,
			}
			if created != nil {
				point.CreatedAt = *created
			}
			if src.kind == "backup" {
				point.SourcePath, _ = node.Options["backup_path"].(string)
			}
			switch row["state"] {
			case "2":
				point.State = "ready"
			case "3":
				point.State = "failed"
			}
			uncertainOrigin := false
			for _, migration := range moved[instance.ID] {
				if created == nil || migration == nil || !migration.Before(*created) {
					uncertainOrigin = true
					break
				}
			}
			if uncertainOrigin {
				point.SourceNodeID, point.SourceNodeName, point.SourcePath = "", "", ""
			}
			if point.State == "ready" && (uncertainOrigin || !legacyRecoveryName.MatchString(name) || (src.kind == "backup" && point.SourcePath == "")) {
				point.State = "unverified"
				report.Warnf("legacy %s row %s has uncertain source or protocol name; changes require verification", src.kind, row["id"])
			}
			// Existing SQLite model uses a short protocol name. Keep oversized
			// names only in the raw archive and refuse to send them to a node.
			if len(name) > 64 || name == "" {
				report.Warnf("legacy %s row %s has no usable protocol name; preserved in source archive", src.kind, row["id"])
				continue
			}
			points = append(points, point)
		}
	}

	var rules []master.InstanceNetworkRule
	for _, src := range []struct{ table, kind string }{{"firewall_vps", "firewall"}, {"forward_port_vps", "port"}, {"forward_domain_vps", "domain"}} {
		for _, row := range resourceLegacyRows(tables, src.table) {
			instance, ok := byID[ID("instance", row["host_id"])]
			node, validNode := byNode[instance.NodeID]
			if !ok || !validNode || (row["host_name"] != "" && row["host_name"] != instance.Name) {
				report.Warnf("legacy %s row %s has no matching imported host; preserved in source archive", src.kind, row["id"])
				continue
			}
			item := legacyRule(row, src.kind, instance, node)
			if item.State == "unverified" {
				report.Warnf("legacy %s row %s has unsupported or uncertain protocol fields; kept for review", src.kind, row["id"])
			}
			rules = append(rules, item)
		}
	}
	return points, rules, nil
}

func legacyRule(row map[string]string, kind string, instance master.Instance, node master.Node) master.InstanceNetworkRule {
	return convertLegacyRule(row, kind, instance, node, false)
}

// PortSource describes an archived port's old import projection and its
// corrected projection. Instance names and node configuration also come from
// the archive so a repair can detect changes after import.
type PortSource struct {
	Previous, Current master.InstanceNetworkRule
	InstanceName      string
	Node              master.Node
}

func ArchivedPortSources(tables map[string][]map[string]string) ([]PortSource, error) {
	for _, name := range []string{"host_vps", "servers_node", "forward_port_vps"} {
		if _, ok := tables[name]; !ok {
			return nil, fmt.Errorf("snapshot missing table %s", name)
		}
	}
	report := &Report{}
	nodes, err := buildNodes(tables, report)
	if err != nil {
		return nil, err
	}
	byNode := make(map[string]master.Node, len(nodes))
	for _, node := range nodes {
		byNode[node.ID] = node
	}
	var instances []master.Instance
	seen := map[string]bool{}
	for _, row := range tables["host_vps"] {
		id := ID("instance", row["id"])
		if !legacyPositiveID(row["id"]) || seen[id] {
			return nil, fmt.Errorf("legacy instances contain a missing or duplicate ID")
		}
		seen[id] = true
		if !isLiveLegacyHost(row) {
			continue
		}
		node := byNode[ID("node", row["node_id"])]
		if node.ID == "" || node.Type != legacyNodeType(row["virtual_type"]) {
			continue
		}
		instances = append(instances, master.Instance{ID: id, NodeID: node.ID, Name: row["host_name"],
			Network: legacyInstanceNetwork(row, node, tables, report)})
	}
	seen = map[string]bool{}
	for _, row := range tables["forward_port_vps"] {
		if !legacyPositiveID(row["id"]) || seen[row["id"]] {
			return nil, fmt.Errorf("legacy port rules contain a missing or duplicate ID")
		}
		seen[row["id"]] = true
	}
	return legacyPortSources(tables, nodes, instances), nil
}

func legacyPortSources(tables map[string][]map[string]string, nodes []master.Node, instances []master.Instance) []PortSource {
	byNode := make(map[string]master.Node, len(nodes))
	byInstance := make(map[string]master.Instance, len(instances))
	for _, node := range nodes {
		byNode[node.ID] = node
	}
	for _, instance := range instances {
		byInstance[instance.ID] = instance
	}
	var sources []PortSource
	for _, row := range resourceLegacyRows(tables, "forward_port_vps") {
		instance, known := byInstance[ID("instance", row["host_id"])]
		node, nodeKnown := byNode[instance.NodeID]
		if !known || !nodeKnown || (row["host_name"] != "" && row["host_name"] != instance.Name) {
			continue
		}
		sources = append(sources, PortSource{
			Previous: convertLegacyRule(row, "port", instance, node, true),
			Current:  legacyRule(row, "port", instance, node), InstanceName: instance.Name, Node: node,
		})
	}
	return sources
}

func convertLegacyRule(row map[string]string, kind string, instance master.Instance, node master.Node, previousImport bool) master.InstanceNetworkRule {
	rule := master.NetworkRule{Kind: kind, Name: strings.TrimSpace(row["name"])}
	state, message := "ready", ""
	unverified := func() {
		state, message = "unverified", "旧版规则字段需核实，已保留原记录"
	}
	location := master.NetworkRuleLocation(node)
	destIP := func() string {
		primary, _ := instance.Network["eth1"].(map[string]any)
		ip, _ := primary["ip"].(string)
		return resourceLegacyFirst(row["dip"], ip)
	}
	useOldForward := func() {
		old := strings.TrimSpace(row["api_url"])
		if old == "" || old == "0" {
			return
		}
		address := old
		if !strings.Contains(address, "://") {
			address = "http://" + address
		}
		parsed, err := url.Parse(address)
		if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
			unverified()
			return
		}
		// An old api_url may be a display alias and may have since changed.
		// Retain it for claim calculation but do not dispatch to an
		// unverified location until an operator confirms the original node.
		current := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(location.ForwardURL, "http://"), "https://"), "/")
		previous := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(old, "http://"), "https://"), "/")
		if current != "" && !strings.EqualFold(current, previous) {
			unverified()
		}
		location.ForwardURL = old
	}
	switch kind {
	case "firewall":
		rule.Direction = strings.ToLower(strings.TrimSpace(row["direction"]))
		rule.Method = strings.ToLower(strings.TrimSpace(row["method"]))
		rule.IP, rule.Port = resourceLegacyFirst(row["start_ip"], "ANY"), resourceLegacyFirst(row["start_port"], "ANY")
		rule.Protocol = strings.ToUpper(resourceLegacyFirst(row["protocol"], "ANY"))
		rule.Priority = strings.TrimSpace(row["priority"])
		if rule.IP == "0.0.0.0" || rule.IP == "0.0.0.0/0" || strings.EqualFold(rule.IP, "any") {
			rule.IP = "ANY"
		}
		if rule.Port == "-1" || strings.EqualFold(rule.Port, "any") {
			rule.Port = "ANY"
		}
		if rule.Protocol == "ALL" {
			rule.Protocol = "ANY"
		}
		switch strings.TrimSpace(row["state"]) {
		case "1":
		case "2":
			state = "inactive"
		default:
			unverified()
		}
		for _, oldRange := range []struct {
			key, start string
		}{{"end_ip", rule.IP}, {"end_port", rule.Port}} {
			if end := strings.TrimSpace(row[oldRange.key]); end != "" && !strings.EqualFold(end, oldRange.start) {
				unverified()
			}
		}
		if rule.Name == "" || !slices.Contains([]string{"in", "out"}, rule.Direction) || !slices.Contains([]string{"accept", "drop"}, rule.Method) {
			unverified()
		}
	case "port":
		rule.Protocol = strings.ToLower(strings.TrimSpace(row["port_type"]))
		rule.SourcePort = legacyCanonicalPort(row["sport"])
		rule.DestinationPort = legacyCanonicalPort(row["dport"])
		rule.DestinationIP = destIP()
		if rule.SourcePort == "" || rule.DestinationPort == "" || legacyIP(rule.DestinationIP) == "" {
			unverified()
		}
		if rule.SourcePort == "" {
			rule.SourcePort = strings.TrimSpace(row["sport"])
		}
		if rule.DestinationPort == "" {
			rule.DestinationPort = strings.TrimSpace(row["dport"])
		}
		if previousImport && node.Type == "kvm" {
			useOldForward()
			if !legacyKVMForwardingMatchesNode(location) {
				unverified()
			}
		} else if node.Type == "kvm" {
			// Ecs.php saves the public alias in api_url after Kvm.php
			// dispatches to node_ip. The Go client uses a blank forwarding
			// override to dispatch to that VM node.
			previous := convertLegacyRule(row, kind, instance, node, true)
			location.LegacyPort = true
			location.LegacyPortPreviousURL = previous.Location.ForwardURL
			location.LegacyPortAllocatorURL = location.ForwardURL
			location.ForwardURL = ""
			if legacyIP(row["dip"]) == "" {
				unverified()
			}
		}
		if !previousImport {
			rule.LegacySystem = strings.TrimSpace(row["sys"]) == "2"
			if old := strings.TrimSpace(row["api_url"]); old != "" && old != "0" {
				if origin, err := legacyNodeOrigin(old); err == nil {
					public, _ := url.Parse(origin)
					rule.LegacyPublicAddress = public.Hostname()
				}
			}
		}
	case "domain":
		rule.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(row["domain"]), "."))
		rule.DestinationIP = destIP()
		if rule.Domain == "" || legacyIP(rule.DestinationIP) == "" {
			unverified()
		}
		switch node.Type {
		case "kvm":
			location.ForwardURL = ""
		case "hyperv":
			useOldForward()
			if _, err := legacyNodeOrigin(location.ForwardURL); err != nil {
				unverified()
			}
		default:
			unverified()
		}
	}
	return master.InstanceNetworkRule{ID: ID("legacy-"+kind, row["id"]), InstanceID: instance.ID,
		NodeID: node.ID, State: state, Message: message, Location: location, Rule: rule}
}

func legacyKVMForwardingMatchesNode(location master.RuleLocation) bool {
	if strings.TrimSpace(location.ForwardURL) == "" {
		return true
	}
	node, err := url.Parse(location.URL)
	if err != nil || node.Hostname() == "" {
		return false
	}
	address := strings.TrimSpace(location.ForwardURL)
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	forward, err := url.Parse(address)
	if err != nil || forward.User != nil || forward.RawQuery != "" || forward.Fragment != "" || (forward.Path != "" && forward.Path != "/") {
		return false
	}
	return node.Scheme == forward.Scheme && strings.EqualFold(node.Hostname(), forward.Hostname()) &&
		(forward.Port() == "" || node.Port() == forward.Port())
}

func legacyCanonicalPort(raw string) string {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return ""
	}
	return strconv.Itoa(port)
}
