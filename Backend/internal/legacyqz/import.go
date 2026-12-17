package legacyqz

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"openqz/internal/master"
)

type Report struct {
	Source   map[string]int `json:"source"`
	Imported map[string]int `json:"imported"`
	Warnings []string       `json:"warnings"`
	Mode     string         `json:"mode,omitempty"`
}

func (r *Report) Warnf(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

func ID(kind, old string) string {
	sum := sha256.Sum256([]byte("openqz/legacy/v1/" + kind + "/" + old))
	return hex.EncodeToString(sum[:16])
}

type Batch struct {
	ExternalIDs     map[string][]string `json:"-"`
	Nodes           []master.Node
	Instances       []master.Instance
	Tasks           []master.Task
	Customers       []master.Customer
	Admins          []master.Admin
	Roles           []master.Role
	Resources       []Resource
	Recovery        []master.RecoveryPoint
	Rules           []master.InstanceNetworkRule
	Site            master.SiteSettings
	SystemPasswords map[string]string `json:"-"`
}

func Prepare(tables map[string][]map[string]string, report *Report) (Batch, error) {
	return prepare(tables, report, false)
}

// PrepareForMaster keeps the installation's own administrator and access policy.
func PrepareForMaster(tables map[string][]map[string]string, report *Report) (Batch, error) {
	return prepare(tables, report, true)
}

func prepare(tables map[string][]map[string]string, report *Report, installed bool) (Batch, error) {
	report.Source, report.Imported = map[string]int{}, map[string]int{}
	for table, rows := range tables {
		report.Source[table] = len(rows)
	}
	for _, table := range []string{"servers_node", "host_vps", "admin_admin", "admin_role", "user", "config"} {
		if _, present := tables[table]; !present {
			return Batch{}, fmt.Errorf("snapshot missing table %s", table)
		}
	}
	var b Batch
	b.ExternalIDs = ExternalIDs(tables)
	var err error
	if b.Nodes, err = buildNodes(tables, report); err != nil {
		return b, err
	}
	if b.Instances, b.Tasks, err = buildInstances(tables, report); err != nil {
		return b, err
	}
	b.SystemPasswords = make(map[string]string)
	for _, row := range tables["host_vps"] {
		if password := row["os_password"]; len(password) <= 512 {
			b.SystemPasswords[ID("instance", row["id"])] = password
		}
	}
	if b.Resources, err = buildResources(tables, report, b.Instances); err != nil {
		return b, err
	}
	if b.Recovery, b.Rules, err = buildAncillary(tables, report, b.Nodes, b.Instances); err != nil {
		return b, err
	}
	if installed {
		report.Warnf("Keeping installed administrator and site settings. Legacy administrator accounts and roles stay in the archive.")
	} else if b.Admins, b.Roles, err = buildAccounts(tables, report); err != nil {
		return b, err
	}
	if b.Customers, err = buildCustomers(tables["user"], report); err != nil {
		return b, err
	}
	b.Site = master.DefaultSiteSettings()
	for _, row := range tables["config"] {
		value := strings.TrimSpace(row["value"])
		switch strings.ToLower(row["name"]) {
		case "name":
			if value != "" && len([]rune(value)) <= 120 {
				b.Site.Title = value
			}
		case "keywords":
			if len([]rune(value)) <= 512 {
				b.Site.Keywords = value
			}
		}
	}
	report.Imported = map[string]int{
		"nodes": len(b.Nodes), "instances": len(b.Instances), "opening_records": len(b.Tasks),
		"customers": len(b.Customers), "admins": len(b.Admins), "roles": len(b.Roles),
		"recovery_points": len(b.Recovery), "network_rules": len(b.Rules),
	}
	for _, resource := range b.Resources {
		report.Imported[resource.Kind]++
	}
	return b, nil
}

// Keep the original numbers, including numbers of archived machines. Their
// archive keys are one-way hashes and cannot be inverted after import.
func ExternalIDs(tables map[string][]map[string]string) map[string][]string {
	out := make(map[string][]string)
	for kind, table := range map[string]string{
		"instance": "host_vps", "lines": "servers_line", "areas": "servers_area",
		"images": "servers_image_config", "products": "product",
	} {
		for _, row := range tables[table] {
			if master.ValidBusinessID(row["id"]) {
				out[kind] = append(out[kind], row["id"])
			}
		}
	}
	return out
}

var legacyAdminName = regexp.MustCompile(`^[\pL\pN][\pL\pN_.-]{0,62}$`)
var customerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

func buildCustomers(rows []map[string]string, report *Report) ([]master.Customer, error) {
	ids, names := map[string]bool{}, map[string]bool{}
	customers := make([]master.Customer, 0, len(rows))
	for _, row := range rows {
		id := row["id"]
		if !legacyPositiveID(id) || ids[id] {
			return nil, fmt.Errorf("legacy customers contain a missing or duplicate ID")
		}
		ids[id] = true
		name := strings.ToLower(strings.TrimSpace(row["username"]))
		if !customerName.MatchString(name) {
			name = "legacy-" + id
			report.Warnf("Customer %s: unsupported login name replaced with %s", id, name)
		}
		if names[name] {
			return nil, fmt.Errorf("legacy customer %s: duplicate normalized username", id)
		}
		names[name] = true
		display := strings.TrimSpace(row["nickname"])
		if display == "" || len(display) > 160 {
			display = name
		}
		customers = append(customers, master.Customer{
			ID: ID("customer", id), Username: name, DisplayName: display, Disabled: true,
			DisableInstanceLogin: row["status"] != "normal" && row["status"] != "1",
		})
	}
	if len(customers) > 0 {
		report.Warnf("Customer accounts are disabled. Review ownership, reset passwords and enable accounts before customer login.")
	}
	return customers, nil
}

func legacyAccountTime(value string) *time.Time {
	zone := time.FixedZone("Asia/Shanghai", 8*3600)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if date, err := time.ParseInLocation(layout, value, zone); err == nil && date.Year() >= 1970 {
			date = date.UTC()
			return &date
		}
	}
	return nil
}

func buildAccounts(tables map[string][]map[string]string, report *Report) ([]master.Admin, []master.Role, error) {
	perms := map[string]string{}
	for _, row := range tables["admin_permission"] {
		if row["status"] == "1" {
			perms[row["id"]] = oldReadPermission(row["href"])
		}
	}
	rolePerms, adminPerms := map[string]map[string]bool{}, map[string]map[string]bool{}
	project := func(rows []map[string]string, key string, dest map[string]map[string]bool) {
		for _, row := range rows {
			if p := perms[row["permission_id"]]; p != "" {
				if dest[row[key]] == nil {
					dest[row[key]] = map[string]bool{}
				}
				dest[row[key]][p] = true
			}
		}
	}
	project(tables["admin_role_permission"], "role_id", rolePerms)
	project(tables["admin_admin_permission"], "admin_id", adminPerms)
	var roles []master.Role
	activeRoles := map[string]bool{}
	for _, row := range tables["admin_role"] {
		id, name := row["id"], strings.TrimSpace(row["name"])
		if id == "" || name == "" {
			return nil, nil, fmt.Errorf("legacy role has no identifier or name")
		}
		role := master.Role{ID: ID("role", id), Name: name, Description: row["desc"],
			Permissions: sortedKeys(rolePerms[id]), CreatedAt: legacyAccountTime(row["create_time"]),
			UpdatedAt: legacyAccountTime(row["update_time"]), ArchivedAt: legacyAccountTime(row["delete_time"])}
		activeRoles[id] = role.ArchivedAt == nil
		roles = append(roles, role)
	}
	links := map[string]map[string]bool{}
	for _, row := range tables["admin_admin_role"] {
		id, role := row["admin_id"], row["role_id"]
		if !activeRoles[role] {
			report.Warnf("Administrator %s assignment to inactive or missing role %s retained in archive", id, role)
			continue
		}
		if links[id] == nil {
			links[id] = map[string]bool{}
		}
		links[id][ID("role", role)] = true
	}
	var admins []master.Admin
	hasSuper := false
	for _, row := range tables["admin_admin"] {
		id, name := row["id"], strings.TrimSpace(row["username"])
		if id == "" || !legacyAdminName.MatchString(name) {
			return nil, nil, fmt.Errorf("administrator %s has an unsupported username", id)
		}
		hash, err := master.WrapLegacyAdminPassword(row["password"])
		if err != nil {
			return nil, nil, fmt.Errorf("administrator %s: %w", id, err)
		}
		admin := master.Admin{Username: name, DisplayName: strings.TrimSpace(row["nickname"]), PasswordHash: hash,
			Disabled: row["status"] != "1", Super: id == "1", RoleIDs: sortedKeys(links[id]),
			Permissions: sortedKeys(adminPerms[id]), CreatedAt: legacyAccountTime(row["create_time"]),
			UpdatedAt: legacyAccountTime(row["update_time"]), ArchivedAt: legacyAccountTime(row["delete_time"])}
		if admin.DisplayName == "" {
			admin.DisplayName = name
		}
		hasSuper = hasSuper || (admin.Super && !admin.Disabled && admin.ArchivedAt == nil)
		admins = append(admins, admin)
	}
	if !hasSuper {
		return nil, nil, fmt.Errorf("active legacy super administrator missing")
	}
	report.Warnf("Non-super administrator permissions are mapped to verified read permissions. Review write grants after cutover; original grants remain in the archive.")
	return admins, roles, nil
}

func sortedKeys(keys map[string]bool) []string {
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func oldReadPermission(href string) string {
	switch strings.ToLower(strings.TrimSpace(href)) {
	case "/admin.admin/index", "/admin.admin/recycle":
		return "admins.read"
	case "/admin.role/index", "/admin.role/recycle":
		return "roles.read"
	case "/admin.admin/log":
		return "audit-logs.read"
	case "/config/index":
		return "settings.read"
	case "/host.vps/index", "/host.vps/iplist":
		return "instances.read"
	case "/servers.node/index":
		return "nodes.read"
	case "/task/index", "/task.task/index":
		return "tasks.read"
	case "/user/index", "/user.user/index":
		return "customers.read"
	case "/servers.area/index", "/servers.ip_pool/index", "/servers.ipv4/index",
		"/servers.ipv4_private/index", "/servers.ipv4_nat/index", "/servers.image_config/index",
		"/servers.image_line/index", "/servers.line/index", "/servers.product/index":
		return "resources.read"
	}
	return ""
}
