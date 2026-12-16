package legacyqz

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"openqz/internal/master"
)

var (
	legacyVMLegalName = regexp.MustCompile(`^[\pL\pN][\pL\pN_.-]{0,62}$`)
	legacyOSFile      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,159}$`)
	legacyIPv4Token   = regexp.MustCompile(`(?:[0-9]+\.){3}[0-9]+`)
	legacyChinaTime   = time.FixedZone("Asia/Shanghai", 8*60*60)
	legacyState       = map[string]string{"2": "running", "3": "stopped", "10": "locked"}
)

func isLiveLegacyHost(row map[string]string) bool {
	return row["from_type"] == "1" && legacyPositiveID(row["node_id"]) &&
		(row["is_delete"] == "" || row["is_delete"] == "0") &&
		legacyState[row["state"]] != "" && legacyVMLegalName.MatchString(row["host_name"])
}

func legacyPositiveID(raw string) bool {
	n, err := strconv.ParseUint(raw, 10, 64)
	return err == nil && n > 0 && raw == strconv.FormatUint(n, 10)
}

func legacyNodeType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "kvm":
		return "kvm"
	case "hyper-v", "hyperv":
		return "hyperv"
	default:
		return ""
	}
}

func legacyNodeOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	withScheme := strings.Contains(raw, "://")
	if !withScheme {
		if ip, err := netip.ParseAddr(raw); err == nil && ip.Is6() {
			raw = "[" + ip.String() + "]"
		}
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") || u.RawQuery != "" ||
		u.Fragment != "" || u.ForceQuery || strings.HasSuffix(u.Host, ":") {
		return "", fmt.Errorf("invalid node origin")
	}
	if port := u.Port(); port != "" {
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil || p == 0 {
			return "", fmt.Errorf("invalid node port")
		}
	} else if !withScheme {
		u.Host = net.JoinHostPort(u.Hostname(), "8000")
	}
	u.Path = ""
	return u.String(), nil
}

func legacyDate(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if v, err := time.ParseInLocation(layout, raw, legacyChinaTime); err == nil && v.Year() > 1 {
			utc := v.UTC()
			return &utc
		}
	}
	if v, err := time.Parse(time.RFC3339, raw); err == nil && v.Year() > 1 {
		utc := v.UTC()
		return &utc
	}
	return nil
}

func legacyNumeric(raw string) (int, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 32)
	return int(n), err == nil && n >= 0
}

func legacyCount(raw string) int {
	n, _ := legacyNumeric(raw)
	if n < 0 {
		return 0
	}
	return n
}

func legacyRowIndex(rows []map[string]string) map[string]map[string]string {
	index := make(map[string]map[string]string, len(rows))
	for _, row := range rows {
		index[row["id"]] = row
	}
	return index
}

func legacyNodeOptions(row map[string]string, tables map[string][]map[string]string, report *Report) map[string]any {
	opt := map[string]any{}
	for _, key := range []string{"switch1", "switch2", "switch3", "dns1", "dns2", "template_path", "backup_path",
		"iso_path", "data_path", "os_path", "forward_url", "vnc_url", "no_port", "mscluster_node_name", "mscluster_name",
		"migrate_node", "cpu_model", "remark", "mdevid"} {
		if v := strings.TrimSpace(row[key]); v != "" {
			opt[key] = v
		}
	}
	for _, key := range []string{"state", "max_type", "cpu_limit", "max_vm_number", "weight", "bandwidth_in",
		"ram_start", "os_iops_min", "os_iops_max", "data_iops_min", "data_iops_max", "os_read", "os_write",
		"data_read", "data_write", "min_port", "max_port", "vlan_id1", "vlan_id2", "is_vnc", "del_type"} {
		if n, ok := legacyNumeric(row[key]); ok {
			opt[key] = n
		}
	}
	for _, key := range []string{"max_vm_memory", "max_vm_os_disk", "max_vm_data_disk"} {
		if n, err := strconv.ParseFloat(strings.TrimSpace(row[key]), 64); err == nil && n >= 0 && !math.IsInf(n, 0) {
			opt[key] = n
		}
	}
	for _, key := range []string{"memory_dynamic", "diff_disk"} {
		if row[key] != "" {
			opt[key] = row[key] == "1"
		}
	}
	if opt["cpu_limit"] == 0 {
		opt["cpu_limit"] = 100
	}
	if opt["state"] == nil {
		// Require an explicit legacy enabled state before permitting new provisioning.
		opt["state"] = 0
	}
	for _, key := range []string{"vlanid1", "vlanid2"} {
		if v, ok := opt[strings.Replace(key, "vlan", "vlan_", 1)]; ok {
			opt[key] = v
		}
	}
	if node, ok := opt["mscluster_node_name"]; ok {
		opt["node_name"] = node
	} else if opt["mscluster_name"] != nil {
		opt["node_name"] = row["node_name"]
	}
	for _, link := range []struct{ key, kind, source string }{
		{"line_id", "lines", "servers_line"},
		{"area_id", "areas", "servers_area"},
		{"ip_pool_id", "ip-pools", "servers_ip_pool"},
	} {
		if old := row[link.key]; legacyPositiveID(old) {
			if legacyRowIndex(tables[link.source])[old] != nil {
				opt[link.key] = ID(link.kind, old)
			} else if report != nil {
				report.Warnf("node %s: dangling %s %s omitted", row["id"], link.key, old)
			}
		}
	}
	return opt
}

func buildNodes(tables map[string][]map[string]string, report *Report) ([]master.Node, error) {
	rows := tables["servers_node"]
	nodes := make([]master.Node, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	names := make(map[string]bool, len(rows))
	for _, row := range rows {
		oldID := row["id"]
		if !legacyPositiveID(oldID) || seen[oldID] {
			return nil, fmt.Errorf("legacy nodes contain a missing or duplicate ID")
		}
		seen[oldID] = true
		name, kind := strings.TrimSpace(row["node_name"]), legacyNodeType(row["virtual_type"])
		origin, err := legacyNodeOrigin(row["node_ip"])
		secret := row["apikey"]
		if kind == "" || err != nil || name == "" || len(name) > 100 || secret == "" || len(secret) > 512 ||
			strings.TrimSpace(secret) != secret || strings.ContainsAny(secret, "\r\n") {
			if report != nil {
				report.Warnf("node %s: unsupported or invalid connection details; retained in archive", oldID)
			}
			continue
		}
		if names[strings.ToLower(name)] {
			return nil, fmt.Errorf("legacy node %s has a duplicate name", oldID)
		}
		names[strings.ToLower(name)] = true
		if report != nil && (row["myrtille_enabled"] == "1" || row["hypervadmin_password"] != "") {
			report.Warnf("node %s: legacy Myrtille configuration and host credentials stay in archive", oldID)
		}
		nodes = append(nodes, master.Node{ID: ID("node", oldID), Name: name, Type: kind, URL: origin, APIKey: secret,
			Options: legacyNodeOptions(row, tables, report), CreatedAt: legacyDate(row["create_time"]), UpdatedAt: legacyDate(row["update_time"])})
	}
	return nodes, nil
}

func buildInstances(tables map[string][]map[string]string, report *Report) ([]master.Instance, []master.Task, error) {
	nodes, err := buildNodes(tables, nil)
	if err != nil {
		return nil, nil, err
	}
	adoptable := make(map[string]master.Node, len(nodes))
	for _, n := range nodes {
		adoptable[n.ID] = n
	}
	rows := tables["host_vps"]
	instances := make([]master.Instance, 0, len(rows))
	history := make([]master.Task, 0, len(rows))
	names := make(map[string]bool, len(rows))
	seen := make(map[string]bool, len(rows))
	customers := legacyRowIndex(tables["user"])
	for _, row := range rows {
		oldID := row["id"]
		if !legacyPositiveID(oldID) || seen[oldID] {
			return nil, nil, fmt.Errorf("legacy instances contain a missing or duplicate ID")
		}
		seen[oldID] = true
		if !isLiveLegacyHost(row) {
			report.Warnf("instance %s: missing node, otherwise unsafe or unfinished (legacy state %s); retained in archive", oldID, row["state"])
			continue
		}
		nodeID := ID("node", row["node_id"])
		node, ok := adoptable[nodeID]
		if !ok || node.Type != legacyNodeType(row["virtual_type"]) {
			report.Warnf("instance %s: no verified destination node and platform mapping; retained in archive", oldID)
			continue
		}
		name := row["host_name"]
		if names[strings.ToLower(name)] {
			return nil, nil, fmt.Errorf("legacy instance %s has a duplicate name", oldID)
		}
		names[strings.ToLower(name)] = true
		i := master.Instance{
			ID: ID("instance", oldID), Name: name, Remark: row["remark"], NodeID: nodeID, State: legacyState[row["state"]],
			CPU: legacyCount(row["cpu"]), MemoryMB: legacyMemoryMB(row["memory"]), DiskGB: legacyCount(row["hard_disks"]),
			SnapshotLimit: legacyCount(row["snapshot_num"]), BackupLimit: legacyCount(row["backup_num"]),
			PortLimit: legacyCount(row["port_num"]), DomainLimit: legacyCount(row["domain_num"]),
			FirewallEnabled: row["firewall_enable"] == "1", NetworkDisabled: row["close_network"] == "2",
			ExpiresAt: legacyDate(row["end_time"]), MountedISO: strings.TrimSpace(row["now_iso"]),
		}
		i.ReinstallLimit, i.ReinstallUsed, i.ReinstallDay = ReinstallQuota(row)
		if i.CPU == 0 || i.MemoryMB == 0 {
			report.Warnf("instance %s: missing or invalid CPU/RAM; preserved source record without guessed capacities", oldID)
		}
		if raw := row["end_time"]; strings.TrimSpace(raw) != "" && !strings.HasPrefix(raw, "0000-00-00") && i.ExpiresAt == nil {
			report.Warnf("instance %s: invalid expiration time; retained original value in archive", oldID)
		}
		if b := strings.ToUpper(strings.TrimSpace(row["bios"])); b == "CD" || b == "IDE" {
			i.BootMode = b
		}
		i.OS, i.OSType = legacyInstanceImage(row, tables)
		if i.OS == "" || i.OSType == "" {
			report.Warnf("instance %s: no verified legacy image; existing VM stays adopted, image-dependent operations require selection", oldID)
		}
		i.Network = legacyInstanceNetwork(row, node, tables, report)
		if raw := row["panel_password"]; raw != "" && len(raw) <= 72 {
			hash, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.DefaultCost)
			if err != nil {
				return nil, nil, fmt.Errorf("instance %s: failed to hash panel credential", oldID)
			}
			i.PanelHash = string(hash)
			i.InitialPanelPassword = raw
		} else {
			report.Warnf("instance %s: no bcrypt-compatible panel password; set a new password before direct login", oldID)
		}
		if old := row["user_id"]; legacyPositiveID(old) {
			if customers[old] == nil {
				report.Warnf("instance %s: missing legacy customer %s; leave assignment empty", oldID, old)
			} else {
				i.CustomerID = ID("customer", old)
			}
		}
		i.OpenedAt = legacyDate(row["buy_time"])
		if i.OpenedAt == nil {
			i.OpenedAt = legacyDate(row["create_time"])
		}
		if i.OpenedAt != nil {
			history = append(history, master.Task{
				ID: ID("instance-opening", oldID), InstanceID: i.ID, Action: "create", State: "succeeded",
				Message: "旧主控开通记录（导入）", CreatedAt: *i.OpenedAt, UpdatedAt: *i.OpenedAt,
			})
		}
		instances = append(instances, i)
	}
	return instances, history, nil
}

func ReinstallQuota(row map[string]string) (limit *int, used, day int) {
	if value, ok := legacyNumeric(row["max_reinstall_num"]); ok {
		limit = &value
	}
	if date := legacyDate(row["reinstall_time"]); date != nil {
		used, day = legacyCount(row["reinstall_num"]), master.ReinstallDate(*date)
	}
	return
}

func legacyMemoryMB(raw string) int {
	n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || n <= 0 || math.IsNaN(n) || n*1024 > math.MaxInt32 {
		return 0
	}
	return int(math.Round(n * 1024))
}

func legacyInstanceImage(host map[string]string, tables map[string][]map[string]string) (string, string) {
	// The original QZ picks the image configuration using os_name when dispatching a VM operation.
	// image_id is a fallback; some editions persist the line-specific row ID there.
	lookup := func(row map[string]string) (string, string) {
		if row == nil {
			return "", ""
		}
		file := strings.TrimSpace(row["file_name"])
		kind := map[string]string{"1": "windows", "2": "centos", "3": "ubuntu", "4": "debian"}[row["os_type"]]
		if kind == "" {
			switch family := strings.ToLower(strings.TrimSpace(row["os_type"])); family {
			case "windows", "centos", "ubuntu", "debian", "linux":
				kind = family
			}
		}
		if !legacyOSFile.MatchString(file) {
			file = ""
		}
		return file, kind
	}
	configuration := tables["servers_image_config"]
	for _, row := range configuration {
		if host["os_name"] != "" && row["os_name"] == host["os_name"] {
			return lookup(row)
		}
	}
	if old := host["image_id"]; legacyPositiveID(old) {
		if row := legacyRowIndex(configuration)[old]; row != nil && (host["os_name"] == "" || row["os_name"] == "") {
			return lookup(row)
		}
		if row := legacyRowIndex(tables["servers_image_line"])[old]; row != nil && row["line_id"] == host["line_id"] &&
			(host["os_name"] == "" || row["os_name"] == host["os_name"]) {
			return lookup(row)
		}
	}
	for _, row := range tables["servers_image_line"] {
		if host["os_name"] != "" && row["os_name"] == host["os_name"] && row["line_id"] == host["line_id"] {
			return lookup(row)
		}
	}
	return "", ""
}

func legacyIP(raw string) string {
	if ip, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil && ip.Is4() && !ip.IsUnspecified() {
		return ip.String()
	}
	return ""
}

func legacyPrimaryIP(raw string) (address, public string) {
	if v := legacyIP(raw); v != "" {
		return v, ""
	}
	if !strings.Contains(raw, "公网") || !strings.Contains(raw, "私网") {
		return "", ""
	}
	ips := legacyIPv4Token.FindAllString(raw, 3)
	if len(ips) == 2 {
		return legacyIP(ips[1]), legacyIP(ips[0])
	}
	return "", ""
}

func legacyNetworkNIC(ip, public string, record map[string]string) map[string]any {
	result := map[string]any{}
	if ip == "" {
		return result
	}
	result["ip"] = ip
	for _, key := range []string{"netmask", "gateway", "mac"} {
		if v := strings.TrimSpace(record[key]); v != "" {
			result[key] = v
		}
	}
	if v := legacyIP(record["bind_ip"]); v != "" {
		public = v
	}
	if public != "" && public != ip {
		result["public_ip"] = public
	}
	return result
}

func legacyInstanceNetwork(host map[string]string, node master.Node, tables map[string][]map[string]string, report *Report) map[string]any {
	creation := make(map[string]any, len(node.Options))
	for key, value := range node.Options {
		creation[key] = value
	}
	for _, key := range []string{"cpu_limit", "os_size", "os_disk_maxiops", "data_disk_maxiops", "os_read", "os_write",
		"data_read", "data_write", "bandwidth_in", "ram_start", "resolution", "gpu_capacity", "metal", "is_vnc"} {
		if n, ok := legacyNumeric(host[key]); ok {
			if key == "cpu_limit" && n == 0 {
				n = 100
			}
			if key == "bandwidth_in" && n == 0 && node.Type == "kvm" {
				n = 100 // KVM sends 100 when the old per-instance value is empty or zero.
			}
			creation[key] = n
		}
	}
	for _, key := range []string{"memory_dynamic", "open_gpu"} {
		if host[key] != "" {
			creation[key] = host[key] == "1"
		}
	}
	nat := host["is_nat"] == "1"
	if nat && node.Type == "kvm" {
		if sw := node.Options["switch3"]; sw != nil {
			creation["switch1"] = sw
		} else {
			creation["switch1"] = "vmbr2"
		}
	}
	primaryIP, externalIP := legacyPrimaryIP(host["ip"])
	privateIP := legacyIP(host["local_ip"])
	table := "servers_ipv4"
	if nat {
		table = "servers_ipv4_nat"
		if externalIP == "" {
			if raw, ok := node.Options["forward_url"].(string); ok {
				if origin, err := legacyNodeOrigin(raw); err == nil {
					u, _ := url.Parse(origin)
					externalIP = u.Hostname()
				}
			}
		}
	}
	find := func(name, ip string) map[string]string {
		var unassigned map[string]string
		for _, rec := range tables[name] {
			if legacyIP(rec["ip"]) != ip || ip == "" {
				continue
			}
			if rec["v_name"] == host["host_name"] {
				return rec
			}
			if rec["v_name"] == "" {
				unassigned = rec
			}
		}
		return unassigned
	}
	primary := legacyNetworkNIC(primaryIP, externalIP, find(table, primaryIP))
	private := legacyNetworkNIC(privateIP, "", find("servers_ipv4_private", privateIP))
	if primaryIP == "" && strings.TrimSpace(host["ip"]) != "" {
		report.Warnf("instance %s: malformed primary address; source value retained in archive", host["id"])
	}
	if primaryIP == privateIP && primaryIP != "" {
		report.Warnf("instance %s: duplicate primary and private address; kept primary only", host["id"])
		private = map[string]any{}
	}
	seen := map[string]bool{"": true, primaryIP: true, privateIP: true}
	attachments, additional := []any{}, []any{}
	add := func(ip, mask string) {
		if seen[ip] {
			return
		}
		seen[ip] = true
		attachments = append(attachments, map[string]any{"ip": ip, "mask": mask})
		additional = append(additional, ip)
	}
	if !nat {
		for _, rec := range tables["servers_ipv4"] {
			if rec["v_name"] == host["host_name"] {
				add(legacyIP(rec["ip"]), strings.TrimSpace(rec["netmask"]))
			}
		}
	}
	for _, fragment := range strings.Split(host["add_ip"], ",") {
		if ip, _ := legacyPrimaryIP(fragment); ip != "" {
			rec := find(table, ip)
			add(ip, strings.TrimSpace(rec["netmask"]))
		} else if strings.TrimSpace(fragment) != "" {
			report.Warnf("instance %s: malformed supplemental address; source value retained in archive", host["id"])
		}
	}
	if len(attachments) > 0 && primaryIP != "" {
		primary["attachip"] = attachments
	}
	return map[string]any{
		"eth1": primary, "eth2": private, "otherip": additional,
		"is_nat": nat, "bandwidth": legacyCount(host["bandwidth"]),
		"traffic": strings.TrimSpace(host["traffic"]),
		"vlanid1": legacyCount(host["vlanid1"]), "vlanid2": legacyCount(host["vlanid2"]),
		"_qz_creation_options": creation,
	}
}
