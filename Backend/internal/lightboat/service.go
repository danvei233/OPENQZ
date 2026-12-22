// Package lightboat adapts the billing plugin's numeric IDs and actions to the
// same master operations as the OpenQZ console. It owns no customer/order data.
package lightboat

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type Repository interface {
	LightboatTask(ctx context.Context, id, key string) (TaskRecord, error)
	Resource(context.Context, string, string) (map[string]any, error)
	Node(context.Context, string) (master.Node, error)
	BillingHosts(context.Context) ([]hostcontrol.Host, error)
	BillingLoads(context.Context) (map[string]int64, map[int64]int64, error)
	BillingTemplateKey(context.Context, string) (string, error)
	LightboatDigest(context.Context) (string, bool, error)
	SaveLightboatDigest(context.Context, string) error
	LightboatIDs(context.Context) (map[string]map[string]string, error)
	BillingTemplateID(context.Context, string, []string) (string, error)
	SearchBillingInstances(context.Context, string, int, int) ([]master.Instance, error)
}
type Hosts interface {
	Hosts(context.Context) ([]hostcontrol.Host, error)
}
type Placement interface {
	BillingHeadroom(context.Context, int64, int, int) (float64, bool)
	BillingPlacement(context.Context, int64, string) (int64, int64, string, error)
}
type Service struct {
	core      *master.Service
	repo      Repository
	hosts     Hosts
	placement Placement
	ids       map[string]numbers
	// Serialize selection through reservation for concurrent orders on the same line.
	orders [64]sync.Mutex
}

// Reserve the old range including deleted records. A fresh installation uses
// ordinary business IDs. An imported one publishes new IDs above the range.
type numbers struct {
	max      int64
	internal map[string]string
	external map[string]int64
}

func New(ctx context.Context, core *master.Service, repo Repository, hosts Hosts, placement Placement) (*Service, error) {
	rows, err := repo.LightboatIDs(ctx)
	if err != nil {
		return nil, err
	}
	s := &Service{core: core, repo: repo, hosts: hosts, placement: placement, ids: make(map[string]numbers)}
	for kind, values := range rows {
		n := numbers{internal: values, external: make(map[string]int64)}
		for old, id := range values {
			num, e := strconv.ParseInt(old, 10, 64)
			if e != nil || !master.ValidBusinessID(old) || num > master.MaxBusinessID/2 {
				return nil, master.ErrInvalid
			}
			n.max = max(n.max, num)
			if id != "" {
				if !master.ValidBusinessID(id) || n.external[id] != 0 {
					return nil, master.ErrConflict
				}
				n.external[id] = num
			}
		}
		s.ids[kind] = n
	}
	return s, nil
}
func (n numbers) public(id string) int64 {
	if old := n.external[id]; old > 0 {
		return old
	}
	if !master.ValidBusinessID(id) {
		return 0
	}
	v, _ := strconv.ParseInt(id, 10, 64)
	return n.max + v
}
func (n numbers) lookup(raw string) (string, error) {
	if !master.ValidBusinessID(raw) {
		return "", invalid("请填写有效的数字编号")
	}
	if id := n.internal[raw]; id != "" {
		return id, nil
	}
	v, _ := strconv.ParseInt(raw, 10, 64)
	id := strconv.FormatInt(v-n.max, 10)
	if v <= n.max || n.external[id] != 0 {
		return "", master.ErrNotFound
	}
	return id, nil
}

var admin = master.Principal{Kind: "admin", ID: "lightboat"}
var zone = time.FixedZone("Asia/Shanghai", 8*3600)

type row = map[string]any

func invalid(msg string) error { return fmt.Errorf("%w: %s", master.ErrInvalid, msg) }
func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func number(v any) int { n, _ := strconv.ParseFloat(text(v), 64); return int(n) }
func integer(f url.Values, key string, fallback, lo, hi int) (int, error) {
	if !f.Has(key) {
		return fallback, nil
	}
	v, err := strconv.Atoi(f.Get(key))
	if err != nil || v < lo || v > hi {
		return 0, invalid(fmt.Sprintf("%s 须为 %d 至 %d 的整数", key, lo, hi))
	}
	return v, nil
}
func date(raw string) (time.Time, error) {
	for _, layout := range []string{time.DateTime, time.DateOnly, time.RFC3339} {
		if v, e := time.ParseInLocation(layout, raw, zone); e == nil {
			return v, nil
		}
	}
	return time.Time{}, invalid("到期时间格式应为 YYYY-MM-DD HH:mm:ss（北京时间）")
}
func (s *Service) Instance(ctx context.Context, f url.Values) (master.Instance, error) {
	id := f.Get("host_id")
	if id == "" {
		id = f.Get("hostid")
	}
	if f.Get("hostid") != "" && id != f.Get("hostid") {
		return master.Instance{}, invalid("host_id 与 hostid 不一致")
	}
	key, err := s.ids["instance"].lookup(id)
	if err != nil {
		return master.Instance{}, err
	}
	return s.core.InstanceSnapshot(ctx, admin, key)
}
func (s *Service) execute(ctx context.Context, action string, f url.Values) (any, error) {
	switch action {
	case "area", "line", "product", "mirror_image":
		return s.catalog(ctx, action, f)
	case "hostlist":
		return s.list(ctx, f)
	case "create_host":
		return s.create(ctx, f)
	}
	i, err := s.Instance(ctx, f)
	if err != nil {
		return nil, err
	}
	switch action {
	case "hostinfo":
		if i.State == "running" || i.State == "stopped" {
			probe, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if fresh, e := s.core.Refresh(probe, admin, i.ID); e == nil {
				i = fresh
			}
		}
		return s.info(ctx, i)
	case "renew":
		next, e := date(f.Get("nextduedate"))
		if e != nil {
			return nil, e
		}
		if !next.After(s.core.Now()) {
			return nil, invalid("续费到期时间必须晚于当前时间")
		}
		if e = s.core.SetInstanceExpiry(ctx, admin, i.ID, &next); e != nil {
			return nil, e
		}
		if i.State == "locked" && i.ExpiryStatus == "" {
			return task(s.core.ActWithWait(ctx, admin, i.ID, master.Operation{Action: "unlock"}, 6*time.Second))
		}
		return "", nil
	case "start", "shutdown", "reboot", "lock", "unlock":
		op := map[string]string{"start": "start", "shutdown": "stop", "reboot": "restart", "lock": "lock", "unlock": "unlock"}[action]
		return task(s.core.ActWithWait(ctx, admin, i.ID, master.Operation{Action: op}, 6*time.Second))
	case "delete":
		return task(s.core.ManageInstance(ctx, i.ID, master.Operation{Action: "delete"}))
	case "elastic_update":
		return s.resize(ctx, i, f)
	case "reset_os":
		return s.reinstall(ctx, i, f)
	case "reset_password":
		pwd := f.Get("password")
		if len(pwd) < 8 || len(pwd) > 128 || strings.ContainsAny(pwd, "\x00\r\n") {
			return nil, invalid("请填写 8 至 128 字节的系统密码")
		}
		_, err := s.core.PortalOperation(ctx, admin, i.ID, "password", row{"password": pwd})
		return "", err
	case "monitor":
		return s.monitor(ctx, i)
	case "snapshot_list", "snapshot_add", "snapshot_del", "snapshot_restore", "backups_list", "backups_add", "backups_del", "backups_restore":
		return s.recovery(ctx, i, action, f)
	default:
		return s.network(ctx, i, action, f)
	}
}
func task(t master.Task, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	receipt := row{"task_id": number(t.ID), "state": t.State}
	switch t.State {
	case "pending", "succeeded", "running":
		return receipt, nil
	default:
		return receipt, fmt.Errorf("%w: 任务 %s 未确认成功，请查看任务中心：%s", master.ErrConflict, t.ID, t.Message)
	}
}
func (s *Service) list(ctx context.Context, f url.Values) (any, error) {
	limit, e := integer(f, "limit", 50, 1, 500)
	if e != nil {
		return nil, e
	}
	page, e := integer(f, "pages", 1, 1, 1000000)
	if e != nil {
		return nil, e
	}
	tag := strings.TrimSpace(f.Get("search_tag"))
	if len(tag) > 255 {
		return nil, invalid("搜索词过长")
	}
	items, e := s.repo.SearchBillingInstances(ctx, tag, limit, (page-1)*limit)
	if e != nil {
		return nil, e
	}
	out := make([]row, 0, len(items))
	for _, i := range items {
		nic, _ := i.Network["eth1"].(row)
		out = append(out, row{"id": s.ids["instance"].public(i.ID), "host_name": i.Name, "ip": text(nic["ip"]), "remark": i.Remark})
	}
	return out, nil
}

func (s *Service) info(ctx context.Context, i master.Instance) (any, error) {
	creds, e := s.core.InstanceCredentials(ctx, admin, i.ID)
	if e != nil {
		return nil, e
	}
	d, e := s.core.PortalConsole(ctx, i)
	if e != nil {
		return nil, e
	}
	states := map[string]int{"running": 2, "stopped": 3, "reinstalling": 4, "reinstall_failed": 5, "locked": 10, "failed": 11, "provisioning": 0, "creating": 0}
	state, ok := states[i.State]
	if !ok {
		state = 1
	}
	end := ""
	if i.ExpiresAt != nil {
		end = i.ExpiresAt.In(zone).Format(time.DateOnly)
	}
	return row{"id": s.ids["instance"].public(i.ID), "host_name": i.Name, "state": state, "cpu": i.CPU, "memory": (i.MemoryMB + 1023) / 1024,
		"hard_disks": i.DiskGB, "bandwidth": number(master.InstanceConfiguration(i.Network)["bandwidth"]), "remote_ip": d.RemoteAddress,
		"panel_password": creds.PanelPassword, "os_password": creds.SystemPassword, "end_time": end}, nil
}
func (s *Service) resize(ctx context.Context, i master.Instance, f url.Values) (any, error) {
	if !f.Has("cpu") && !f.Has("memory") && !f.Has("hard_disks") && !f.Has("bandwidth") && !f.Has("port_num") {
		return nil, invalid("请至少指定一项调配参数")
	}
	op := master.Operation{Action: "update", MemoryMB: i.MemoryMB}
	var e error
	if op.CPU, e = integer(f, "cpu", i.CPU, 1, 256); e != nil {
		return nil, e
	}
	if op.DiskGB, e = integer(f, "hard_disks", i.DiskGB, 0, 131072); e != nil {
		return nil, e
	}
	if f.Has("memory") {
		m, e := integer(f, "memory", 0, 1, 2048)
		if e != nil {
			return nil, e
		}
		op.MemoryMB = m * 1024
	}
	if f.Has("port_num") {
		p, e := integer(f, "port_num", 0, 0, 65535)
		if e != nil {
			return nil, e
		}
		op.PortLimit = &p
	}
	if f.Has("bandwidth") {
		bw, e := integer(f, "bandwidth", 0, 0, 10000000)
		if e != nil {
			return nil, e
		}
		op.Configuration = row{"bandwidth": bw}
	}
	return task(s.core.ManageInstance(ctx, i.ID, op))
}
