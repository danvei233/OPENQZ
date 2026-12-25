package master

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"openqz/domain"
)

const sessionDuration = 24 * time.Hour
const CallbackWindow = 48 * time.Hour

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
var validImage = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,159}$`)

const dummyHash = "$2a$10$C6UzMDM.H6dfI/f/IKcEe.9wbc2aF8QTppzvrBzoZ1kgks3jOXk30O"

type Service struct {
	repo        Repository
	node        NodeClient
	Now         func() time.Time
	ExpiryGuard ExpiryGuard
	expiryMu    sync.Mutex
	portRanges  sync.Map // controller ID -> *portRangeRead
}

func New(repo Repository, node NodeClient) *Service {
	return &Service{repo: repo, node: node, Now: time.Now}
}
func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func passwordHash(password string) (string, error) {
	if len(password) < 8 || len(password) > 72 {
		return "", domain.ErrPasswordLength
	}
	b, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), e
}
func digest(token string) string { d := sha256.Sum256([]byte(token)); return hex.EncodeToString(d[:]) }
func check(password, h string) bool {
	if h == "" {
		h = dummyHash
	}
	return bcrypt.CompareHashAndPassword([]byte(h), []byte(password)) == nil
}
func (s *Service) Bootstrap(ctx context.Context, name, password string) error {
	if !validName.MatchString(name) {
		return ErrInvalid
	}
	if existing, err := s.repo.HasAnyAdmin(ctx); err != nil || existing {
		return err
	}
	hash, e := passwordHash(password)
	if e != nil {
		return e
	}
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		if existing, err := repo.HasAnyAdmin(ctx); err != nil || existing {
			return err
		}
		return repo.AddAdmin(ctx, name, hash)
	})
}
func (s *Service) createSession(ctx context.Context, p Principal) (string, error) {
	token := randomID() + randomID()
	e := s.repo.AddSession(ctx, SessionRecord{Hash: digest(token), Principal: p, ExpiresAt: s.Now().UTC().Add(sessionDuration)})
	return token, e
}
func (s *Service) Session(ctx context.Context, token string) (Principal, error) {
	if len(token) != 64 {
		return Principal{}, ErrUnauthorized
	}
	r, e := s.repo.Session(ctx, digest(token))
	if errors.Is(e, ErrNotFound) {
		return Principal{}, ErrUnauthorized
	}
	if e != nil {
		return Principal{}, e
	}
	if !s.Now().Before(r.ExpiresAt) {
		return Principal{}, ErrUnauthorized
	}
	if r.Principal.Kind == "customer" {
		c, e := s.repo.Customer(ctx, r.Principal.ID)
		if e != nil || c.Disabled {
			return Principal{}, ErrUnauthorized
		}
	}
	if r.Principal.Kind == AdminEmbedPrincipal {
		if err := s.validateAdminEmbedSession(ctx, r); err != nil {
			return Principal{}, err
		}
	}
	if r.Principal.Kind == "admin" || r.Principal.Kind == AdminEmbedPrincipal {
		admin, err := s.repo.Admin(ctx, r.Principal.ID)
		if err != nil || admin.Disabled {
			return Principal{}, ErrUnauthorized
		}
	}
	if r.Principal.Kind == "instance" {
		instance, err := s.repo.Instance(ctx, r.Principal.ID)
		if err != nil {
			return Principal{}, ErrUnauthorized
		}
		if instance.CustomerID != "" {
			customer, err := s.repo.Customer(ctx, instance.CustomerID)
			if err != nil || (customer.Disabled && customer.DisableInstanceLogin) {
				return Principal{}, ErrUnauthorized
			}
		}
	}
	return r.Principal, nil
}
func (s *Service) Logout(ctx context.Context, token string) error {
	if len(token) != 64 {
		return nil
	}
	return s.repo.DeleteSession(ctx, digest(token))
}
func (s *Service) LoginAdmin(ctx context.Context, name, password string) (string, error) {
	admin, e := s.repo.Admin(ctx, name)
	ok := adminPasswordMatches(password, admin.PasswordHash)
	if e != nil || !ok || admin.Disabled {
		return "", ErrUnauthorized
	}
	token := randomID() + randomID()
	e = s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		current, err := repo.Admin(ctx, admin.Username)
		if errors.Is(err, ErrNotFound) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		if current.Disabled || current.PasswordHash != admin.PasswordHash {
			return ErrUnauthorized
		}
		return repo.AddSession(ctx, SessionRecord{
			Hash: digest(token), Principal: Principal{Kind: "admin", ID: current.Username},
			ExpiresAt: s.Now().UTC().Add(sessionDuration),
		})
	})
	if e != nil {
		return "", e
	}
	return token, nil
}
func (s *Service) LoginPortal(ctx context.Context, mode, name, password string) (string, error) {
	switch mode {
	case "customer":
		c, e := s.repo.CustomerByName(ctx, name)
		ok := check(password, c.PasswordHash)
		if e != nil || !ok || c.Disabled {
			return "", ErrUnauthorized
		}
		return s.createSession(ctx, Principal{Kind: mode, ID: c.ID})
	case "instance":
		i, e := s.repo.InstanceByName(ctx, name)
		ok := check(password, i.PanelHash)
		if e != nil || !ok {
			return "", ErrUnauthorized
		}
		if i.CustomerID != "" {
			customer, err := s.repo.Customer(ctx, i.CustomerID)
			if err != nil || (customer.Disabled && customer.DisableInstanceLogin) {
				return "", ErrUnauthorized
			}
		}
		return s.createSession(ctx, Principal{Kind: mode, ID: i.ID})
	default:
		return "", ErrInvalid
	}
}
func (s *Service) AddCustomer(ctx context.Context, username, display, password string) (Customer, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	display = strings.TrimSpace(display)
	if !validName.MatchString(username) || display == "" || len(display) > 160 {
		return Customer{}, ErrInvalid
	}
	h, e := passwordHash(password)
	if e != nil {
		return Customer{}, e
	}
	id, e := s.nextID(ctx)
	if e != nil {
		return Customer{}, e
	}
	c := Customer{ID: id, Username: username, DisplayName: display, PasswordHash: h}
	return c, s.repo.AddCustomer(ctx, c)
}
func (s *Service) Customers(ctx context.Context) ([]Customer, error) { return s.repo.Customers(ctx) }
func (s *Service) AddNodeValidation(n Node, credential string) (Node, error) {
	u, e := url.Parse(n.URL)
	if e != nil || u.Hostname() == "" || !(u.Scheme == "http" || u.Scheme == "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return Node{}, domain.ErrNodeURL
	}
	if (n.Type != "kvm" && n.Type != "hyperv") || strings.TrimSpace(n.Name) == "" || len(n.Name) > 100 || credential == "" || len(credential) > 512 || strings.ContainsAny(credential, "\r\n") {
		return Node{}, ErrInvalid
	}
	return n, nil
}
func (s *Service) AddNode(ctx context.Context, n Node) (Node, error) {
	if _, err := s.AddNodeValidation(n, n.APIKey); err != nil {
		return Node{}, err
	}
	n.Name = strings.TrimSpace(n.Name)
	n.URL = strings.TrimRight(n.URL, "/")
	var err error
	n.ID, err = s.nextID(ctx)
	if err != nil {
		return Node{}, err
	}
	return n, s.repo.AddNode(ctx, n)
}
func (s *Service) Nodes(ctx context.Context) ([]Node, error) { return s.repo.Nodes(ctx) }
func (s *Service) Instances(ctx context.Context, p Principal) ([]Instance, error) {
	return s.repo.Instances(ctx, p)
}
func DefaultExpirySettings() ExpirySettings {
	return ExpirySettings{Enabled: false, Action: "shutdown", GracePeriodHours: 72, Rules: []ExpiryRule{}}
}
func (s *Service) GetExpirySettings(ctx context.Context) (ExpirySettings, error) {
	return s.repo.ExpirySettings(ctx)
}
func (s *Service) SaveExpirySettings(ctx context.Context, settings ExpirySettings) error {
	s.expiryMu.Lock()
	defer s.expiryMu.Unlock()
	previous, err := s.repo.ExpirySettings(ctx)
	if err != nil {
		return err
	}
	now := s.Now().UTC()
	settings.EffectiveFrom = previous.EffectiveFrom
	if s.ExpiryGuard.ArmOnSave && settings.EffectiveFrom == nil {
		settings.EffectiveFrom = &now
	}
	if err := validateExpiryRule(settings.defaultRule()); err != nil {
		return err
	}
	settings.DeleteFrom = deletionStart(settings.defaultRule(), previous.defaultRule(), now)
	seen := make(map[string]struct{}, len(settings.Rules))
	for index := range settings.Rules {
		rule := &settings.Rules[index]
		rule.NodeID = strings.TrimSpace(rule.NodeID)
		if err := validateExpiryRule(*rule); err != nil {
			return err
		}
		if rule.NodeID == "" {
			return ErrInvalid
		}
		rule.DeleteFrom = deletionStart(*rule, resolveExpiryPolicy(previous, rule.NodeID), now)
		if _, exists := seen[rule.NodeID]; exists {
			return ErrInvalid
		}
		seen[rule.NodeID] = struct{}{}
		if _, err := s.repo.Node(ctx, rule.NodeID); err != nil {
			return err
		}
	}
	return s.repo.SaveExpirySettings(ctx, settings)
}
func validExpiryAction(action string) bool { return action == "shutdown" || action == "disconnect" }

func (s *Service) SetInstanceExpiry(ctx context.Context, p Principal, id string, expiresAt *time.Time) error {
	if p.Kind != "admin" {
		return ErrUnauthorized
	}
	s.expiryMu.Lock()
	defer s.expiryMu.Unlock()
	now := s.Now().UTC()
	if expiresAt != nil {
		value := expiresAt.UTC()
		if !value.After(now) {
			return ErrInvalid
		}
		expiresAt = &value
	}
	instance, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if instance.State == "deleting" {
		return conflict("INSTANCE_DELETING", "实例删除任务已提交，请查看任务中心。")
	}
	restore := instance.ExpiryStatus == "restoring" ||
		(instance.ExpiryDeadline != nil && !now.After(instance.ExpiryDeadline.Add(time.Duration(instance.ExpiryGracePeriodHours)*time.Hour)))
	return s.repo.SetInstanceExpiry(ctx, id, expiresAt, restore)
}

func (s *Service) ReleaseExpiry(ctx context.Context, p Principal, id string) error {
	if p.Kind != "admin" {
		return ErrUnauthorized
	}
	s.expiryMu.Lock()
	defer s.expiryMu.Unlock()
	instance, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if instance.ExpiryStatus != "applied" || instance.BusyTask != "" {
		return ErrConflict
	}
	if instance.ExpiresAt != nil && !instance.ExpiresAt.After(s.Now().UTC()) {
		return fmt.Errorf("%w: 请先续期或清除已过的到期时间", ErrConflict)
	}
	return s.repo.SetInstanceExpiry(ctx, id, instance.ExpiresAt, true)
}

func (s *Service) ProcessExpiry(ctx context.Context) error {
	if s.ExpiryGuard.Disabled {
		return nil
	}
	s.expiryMu.Lock()
	defer s.expiryMu.Unlock()

	settings, err := s.repo.ExpirySettings(ctx)
	if err != nil {
		return err
	}
	if s.ExpiryGuard.ArmOnSave && settings.EffectiveFrom == nil {
		return nil
	}
	now := s.Now().UTC()
	instances, err := s.repo.ExpiryCandidates(ctx, now)
	if err != nil {
		return err
	}
	failures := make([]error, 0)
	for _, instance := range instances {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		switch instance.ExpiryStatus {
		case "restoring":
			if restoreErr := s.restoreExpired(ctx, instance); restoreErr != nil {
				failures = append(failures, fmt.Errorf("restore instance %s: %w", instance.ID, restoreErr))
			}
			continue
		case "applying":
			if applyErr := s.applyExpirySnapshot(ctx, instance, true); applyErr != nil {
				failures = append(failures, fmt.Errorf("apply expiry to instance %s: %w", instance.ID, applyErr))
			}
			continue
		}
		if instance.ExpiresAt == nil || instance.ExpiresAt.After(now) || (settings.EffectiveFrom != nil && instance.ExpiresAt.Before(*settings.EffectiveFrom)) {
			continue
		}
		policy := resolveExpiryPolicy(settings, instance.NodeID)
		if !policy.Enabled || validateExpiryRule(policy) != nil || now.Before(instance.ExpiresAt.AddDate(0, 0, policy.StopAfterDays)) {
			continue
		}
		if instance.ExpiryStatus == "applied" {
			if s.deletionDue(instance, policy, now) {
				if _, err := s.manageInstance(ctx, instance.ID, Operation{Action: "delete"}, instance.ExpiresAt); err != nil {
					failures = append(failures, fmt.Errorf("delete expired instance %s: %w", instance.ID, err))
				}
			}
			continue
		}
		if applyErr := s.beginExpiry(ctx, instance, policy, now); applyErr != nil {
			failures = append(failures, fmt.Errorf("apply expiry to instance %s: %w", instance.ID, applyErr))
		}
	}
	return errors.Join(failures...)
}

func resolveExpiryPolicy(settings ExpirySettings, nodeID string) ExpiryRule {
	for _, rule := range settings.Rules {
		if rule.NodeID == nodeID {
			return rule
		}
	}
	return settings.defaultRule()
}

func (s *Service) beginExpiry(ctx context.Context, instance Instance, policy ExpiryRule, now time.Time) error {
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return err
	}
	state, err := s.node.Execute(ctx, node, instance, Operation{Action: "state"})
	if err != nil {
		return err
	}
	if state.State != "running" && state.State != "stopped" {
		return domain.ErrNodeState
	}
	snapshot := ExpirySnapshot{
		Status: "applying", Action: policy.Action, GracePeriodHours: policy.StopAfterDays*24 + policy.GracePeriodHours,
		PreviousState: state.State, PreviousNetworkDisabled: instance.NetworkDisabled,
		Deadline: *instance.ExpiresAt, AppliedAt: now,
	}
	if err := s.repo.SetExpirySnapshot(ctx, instance.ID, snapshot); err != nil {
		return err
	}
	instance.ExpiryStatus = snapshot.Status
	instance.ExpiryAction = snapshot.Action
	instance.ExpiryGracePeriodHours = snapshot.GracePeriodHours
	instance.ExpiryPreviousState = snapshot.PreviousState
	instance.ExpiryPreviousNetworkDisabled = snapshot.PreviousNetworkDisabled
	instance.ExpiryDeadline = &snapshot.Deadline
	instance.ExpiryAppliedAt = &snapshot.AppliedAt
	return s.applyExpirySnapshot(ctx, instance, false)
}

func (s *Service) applyExpirySnapshot(ctx context.Context, instance Instance, resumed bool) error {
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return err
	}
	switch instance.ExpiryAction {
	case "shutdown":
		if instance.ExpiryPreviousState == "running" {
			if resumed {
				current, err := s.node.Execute(ctx, node, instance, Operation{Action: "state"})
				if err != nil {
					return err
				}
				if current.State == "stopped" {
					break
				}
			}
			result, err := s.node.Execute(ctx, node, instance, Operation{Action: "stop", TaskID: randomID()})
			if err != nil {
				return err
			}
			if result.Pending || result.State != "stopped" {
				return nil
			}
		}
	case "disconnect":
		if !instance.ExpiryPreviousNetworkDisabled {
			result, err := s.node.Execute(ctx, node, instance, Operation{Action: "disconnect", TaskID: randomID()})
			if err != nil {
				return err
			}
			if result.Pending {
				return nil
			}
		}
	default:
		return ErrInvalid
	}
	snapshot := snapshotFromInstance(instance, "applied")
	snapshot.AppliedAt = *instance.ExpiryAppliedAt
	networkDisabled := instance.ExpiryPreviousNetworkDisabled
	if instance.ExpiryAction == "disconnect" {
		networkDisabled = true
	}
	snapshot.NetworkDisabled = networkDisabled
	return s.repo.SetExpirySnapshot(ctx, instance.ID, snapshot)
}

func (s *Service) restoreExpired(ctx context.Context, instance Instance) error {
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return err
	}
	switch instance.ExpiryAction {
	case "shutdown":
		if instance.ExpiryPreviousState == "running" {
			if _, err := s.node.Execute(ctx, node, instance, Operation{Action: "start"}); err != nil {
				return err
			}
		}
	case "disconnect":
		if !instance.ExpiryPreviousNetworkDisabled {
			if _, err := s.node.Execute(ctx, node, instance, Operation{Action: "connect", TaskID: randomID()}); err != nil {
				return err
			}
		}
	default:
		return ErrInvalid
	}
	return s.repo.ClearExpirySnapshot(ctx, instance.ID, instance.ExpiryPreviousState, instance.ExpiryPreviousNetworkDisabled)
}

func snapshotFromInstance(instance Instance, status string) ExpirySnapshot {
	snapshot := ExpirySnapshot{
		Status: status, Action: instance.ExpiryAction, GracePeriodHours: instance.ExpiryGracePeriodHours,
		PreviousState: instance.ExpiryPreviousState, PreviousNetworkDisabled: instance.ExpiryPreviousNetworkDisabled,
		NetworkDisabled: instance.NetworkDisabled,
	}
	if instance.ExpiryAppliedAt != nil {
		snapshot.AppliedAt = *instance.ExpiryAppliedAt
	}
	if instance.ExpiryDeadline != nil {
		snapshot.Deadline = *instance.ExpiryDeadline
	}
	return snapshot
}
func (s *Service) Get(ctx context.Context, p Principal, id string) (Instance, error) {
	i, e := s.repo.Instance(ctx, id)
	if e != nil {
		return i, e
	}
	switch p.Kind {
	case "admin":
		return i, nil
	case AdminEmbedPrincipal:
		if i.ID == p.InstanceID {
			return i, nil
		}
	case "instance":
		if i.ID == p.ID {
			return i, nil
		}
	case "customer":
		if i.CustomerID != "" && i.CustomerID == p.ID {
			return i, nil
		}
	}
	return Instance{}, ErrNotFound
}

// InstanceSnapshot reads the authorized master record without waiting on a node.
func (s *Service) InstanceSnapshot(ctx context.Context, p Principal, id string) (Instance, error) {
	i, e := s.Get(ctx, p, id)
	if i.ReinstallDay != ReinstallDate(s.Now()) {
		i.ReinstallUsed = 0
	}
	return i, e
}
func (s *Service) Refresh(ctx context.Context, p Principal, id string) (Instance, error) {
	i, e := s.InstanceSnapshot(ctx, p, id)
	if e != nil || i.State == "failed" || (i.State == "locked" && i.BusyTask == "") || i.ExpiryStatus != "" {
		return i, e
	}
	if i.BusyTask != "" {
		return s.refreshNodePower(ctx, i)
	}
	n, e := s.repo.Node(ctx, i.NodeID)
	if e != nil {
		return i, nil
	}
	r, e := s.node.Execute(ctx, n, i, Operation{Action: "state"})
	if e == nil && r.State != "" {
		i.State = r.State
	}
	return i, nil
}
func (s *Service) Assign(ctx context.Context, id, cid string) error {
	instance, err := s.repo.Instance(ctx, id)
	if err != nil {
		return err
	}
	if cid != "" {
		c, e := s.repo.Customer(ctx, cid)
		if e != nil {
			return e
		}
		if c.Disabled {
			return ErrInvalid
		}
		cid = c.ID
	}
	return s.repo.Assign(ctx, instance.ID, cid)
}
func validOS(image, osType, password string) bool {
	if !validImage.MatchString(image) || len(password) < 8 || len(password) > 128 || strings.ContainsAny(password, "\x00\r\n") {
		return false
	}
	switch osType {
	case "windows", "centos", "ubuntu", "debian":
		return true
	default:
		return false
	}
}
func (s *Service) Create(ctx context.Context, i Instance, osPassword, panelPassword string) (Task, error) {
	return s.create(ctx, i, osPassword, panelPassword, nil)
}

func (s *Service) create(ctx context.Context, i Instance, osPassword, panelPassword string, allocation *NetworkAllocation) (Task, error) {
	if !validName.MatchString(i.Name) || i.CPU < 1 || i.CPU > 256 || i.MemoryMB < 128 || i.MemoryMB > 2097152 || i.DiskGB < 0 || i.DiskGB > 131072 || i.SnapshotLimit < 0 || i.SnapshotLimit > 1000 || i.BackupLimit < 0 || i.BackupLimit > 1000 || !validOS(i.OS, i.OSType, osPassword) {
		return Task{}, ErrInvalid
	}
	i.Remark = strings.TrimSpace(i.Remark)
	if len(i.Remark) > 512 {
		return Task{}, ErrInvalid
	}
	if i.PortLimit < 0 || i.PortLimit > 65535 || i.DomainLimit < 0 || i.DomainLimit > 10000 {
		return Task{}, ErrInvalid
	}
	if i.ReinstallLimit != nil && (*i.ReinstallLimit < 0 || *i.ReinstallLimit > 1000) {
		return Task{}, ErrInvalid
	}
	if i.ExpiresAt != nil {
		expiry := i.ExpiresAt.UTC()
		if !expiry.After(s.Now().UTC()) {
			return Task{}, ErrInvalid
		}
		i.ExpiresAt = &expiry
	}
	n, e := s.repo.Node(ctx, i.NodeID)
	if e != nil {
		return Task{}, e
	}
	if disabledNode(n.Options) {
		return Task{}, fmt.Errorf("%w: 节点已停用", ErrConflict)
	}
	i.NodeID = n.ID
	if i.ControllerHostID > 0 {
		if _, managed := s.node.(placementReader); managed {
			if allocation == nil {
				return Task{}, ErrInvalid
			}
			policy, err := s.managedNetwork(ctx, n, i.ControllerHostID, i.NetworkID)
			if err != nil {
				return Task{}, err
			}
			if policy.Role != allocation.Mode {
				return Task{}, ErrInvalid
			}
			if err = s.validateManagedImage(ctx, n, i); err != nil {
				return Task{}, err
			}
			if checker, ok := s.node.(interface {
				CheckStartupMemory(context.Context, int64, int) error
			}); ok && n.Type == "hyperv" {
				if err = checker.CheckStartupMemory(ctx, i.ControllerHostID, i.MemoryMB); err != nil {
					return Task{}, err
				}
			}
			n.AllocationNetwork = policy
		}
	}
	h, e := passwordHash(panelPassword)
	if e != nil {
		return Task{}, e
	}
	i.ID, e = s.nextID(ctx)
	if e != nil {
		return Task{}, e
	}
	i.Name = strings.ToLower(i.Name)
	i.State = "provisioning"
	i.CustomerID = ""
	i.PanelHash = h
	i.InitialPanelPassword = panelPassword
	network := make(map[string]any, len(i.Network)+1)
	for key, value := range i.Network {
		if key != "_qz_initialize_nat_ports" {
			network[key] = value
		}
	}
	options, e := configuredOptions(n.Options, i.Configuration, i.MemoryMB)
	if e != nil {
		return Task{}, e
	}
	n.Options = options
	for _, key := range []string{"bandwidth", "is_nat"} {
		if _, exists := network[key]; !exists {
			if value, configured := options[key]; configured {
				network[key] = value
			}
		}
	}
	if i.ControllerHostID > 0 {
		if !ManagedTemplate(n.Type, i.OS) || i.StoragePoolID <= 0 || (i.NetworkID == 0 && (network["eth1"] != nil || network["eth2"] != nil)) || network["eth2"] != nil {
			return Task{}, ErrInvalid
		}
		if i.NetworkID > 0 && network["eth1"] == nil && allocation == nil {
			return Task{}, ErrInvalid
		}
		i.ControllerInstanceID, e = strconv.ParseInt(i.ID, 10, 64)
		if e != nil {
			return Task{}, e
		}
		options["managed_pool_id"] = i.StoragePoolID
		options["managed_network_id"] = i.NetworkID
		for _, key := range []string{"managed_system_id", "managed_data_id", "managed_nic_id"} {
			id, err := s.nextID(ctx)
			if err != nil {
				return Task{}, err
			}
			options[key] = id
		}
	}
	i.Network = ConfigurationNetwork(network, options, i.Configuration)
	if allocation != nil {
		isNAT := allocation.Mode == "nat"
		options["is_nat"], i.Network["is_nat"] = isNAT, isNAT
	} else if flag, exists := i.Network["is_nat"]; exists {
		isNAT := configurationFlag(flag)
		if text, ok := flag.(string); ok {
			isNAT = isNAT || strings.EqualFold(text, "true") || strings.EqualFold(text, "yes")
		}
		i.Network["is_nat"] = isNAT
		if isNAT {
			if err := validateManualNATNetwork(i.Network); err != nil {
				return Task{}, err
			}
		}
	}
	op := Operation{Action: "create", OS: i.OS, OSType: i.OSType, Password: osPassword}
	return s.dispatchWithNetworkAllocation(ctx, Principal{Kind: "admin"}, n, i, op, true, allocation)
}
func (s *Service) Act(ctx context.Context, p Principal, id string, op Operation) (Task, error) {
	return s.act(ctx, p, id, op, 0)
}

// ActWithWait lets short-lived clients receive the persisted task if the node
// needs longer to shut down. Validation and task creation are always synchronous.
func (s *Service) ActWithWait(ctx context.Context, p Principal, id string, op Operation, wait time.Duration) (Task, error) {
	return s.act(ctx, p, id, op, wait)
}

func (s *Service) act(ctx context.Context, p Principal, id string, op Operation, wait time.Duration) (Task, error) {
	switch op.Action {
	case "start", "stop", "restart", "poweroff":
	case "lock", "unlock", "recreate":
		if p.Kind != "admin" {
			return Task{}, ErrForbidden
		}
	case "reinstall":
		if !validOS(op.OS, op.OSType, op.Password) {
			return Task{}, ErrInvalid
		}
	default:
		return Task{}, ErrInvalid
	}
	i, e := s.Get(ctx, p, id)
	if e != nil {
		return Task{}, e
	}
	if op.Action == "reinstall" && p.Kind != "admin" {
		if err := s.validatePortalReinstallImage(ctx, p, id, op.OS, op.OSType); err != nil {
			return Task{}, err
		}
	}
	if err := s.instanceOperationConflict(ctx, i); err != nil {
		return Task{}, err
	}
	if (op.Action == "start" || op.Action == "restart") && i.ExpiresAt != nil {
		now := s.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if i.ExpiresAt.Before(today) {
			return Task{}, expiredOperation(domain.OperationName(op.Action), *i.ExpiresAt)
		}
	}
	if (op.Action == "lock" && i.State == "locked") || (op.Action == "unlock" && i.State != "locked") {
		id, err := s.nextID(ctx)
		if err != nil {
			return Task{}, err
		}
		now := s.Now().UTC()
		task := Task{ID: id, CallbackKey: randomID(), InstanceID: i.ID, Action: op.Action, State: "pending", PreviousState: i.State, CreatedAt: now, UpdatedAt: now}
		if err := s.repo.Begin(ctx, i, task, false, p); err != nil {
			return Task{}, err
		}
		if err := s.repo.Finish(ctx, task, "succeeded", i.State, "", s.Now().UTC()); err != nil {
			return Task{}, err
		}
		return s.repo.Task(ctx, id)
	}
	if isPowerAction(op.Action) && op.Action != "lock" && op.Action != "unlock" {
		switch i.State {
		case "locked":
			return Task{}, fmt.Errorf("%w: 实例已锁定，请先解锁后再执行%s", ErrConflict, domain.OperationName(op.Action))
		case "failed":
			return Task{}, fmt.Errorf("%w: 实例创建失败，请先重建或删除实例", ErrConflict)
		case "reinstall_failed":
			return Task{}, fmt.Errorf("%w: 实例重装系统失败，请重新安装系统后再执行%s", ErrConflict, domain.OperationName(op.Action))
		case "creating", "provisioning", "reinstalling", "deleting":
			return Task{}, fmt.Errorf("%w: 实例当前状态为%s，请查看任务记录，待操作完成后再执行%s", ErrConflict, instanceStateName(i.State), domain.OperationName(op.Action))
		}
	}
	if op.Action == "reinstall" && (i.State == "creating" || i.State == "provisioning" || i.State == "failed" || i.State == "locked" || i.State == "reinstalling") {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，请先处理该状态后再重装系统", ErrConflict, instanceStateName(i.State))
	}
	n, e := s.repo.Node(ctx, i.NodeID)
	if e != nil {
		return Task{}, e
	}
	if op.Action == "recreate" {
		if !validOS(i.OS, i.OSType, op.Password) {
			return Task{}, ErrInvalid
		}
		op.OS, op.OSType = i.OS, i.OSType
		if i.ControllerHostID > 0 && i.State != "failed" && i.State != "running" && i.State != "stopped" && i.State != "reinstall_failed" {
			return Task{}, ErrConflict
		}
	}
	if op.Action == "recreate" || op.Action == "reinstall" {
		options, ok := i.Network["_qz_creation_options"].(map[string]any)
		if !ok {
			hostID, _, bindingErr := ControllerIDs(n, i)
			if bindingErr != nil {
				return Task{}, bindingErr
			}
			if hostID == 0 {
				return Task{}, fmt.Errorf("%w: 实例缺少原始配置，需先补全实例参数", ErrConflict)
			}
		} else {
			hostID, _, bindingErr := ControllerIDs(n, i)
			if bindingErr != nil {
				return Task{}, bindingErr
			}
			if hostID > 0 {
				copied := make(map[string]any, len(options)+1)
				for key, value := range options {
					copied[key] = value
				}
				copied["controllerHostId"] = hostID
				options = copied
			}
			n.Options = options
		}
	}
	return s.beginDispatch(ctx, p, n, i, op, false, nil, wait)
}
func (s *Service) UpdateInstanceRemark(ctx context.Context, id, remark string) (Instance, error) {
	remark = strings.TrimSpace(remark)
	if len(remark) > 512 {
		return Instance{}, ErrInvalid
	}
	if err := s.repo.UpdateInstanceRemark(ctx, id, remark); err != nil {
		return Instance{}, err
	}
	return s.repo.Instance(ctx, id)
}

func (s *Service) ManageInstance(ctx context.Context, id string, op Operation) (Task, error) {
	return s.manageInstance(ctx, id, op, nil)
}

func (s *Service) manageInstance(ctx context.Context, id string, op Operation, expectedExpiry *time.Time) (Task, error) {
	if op.Action != "delete" && op.Action != "update" {
		return Task{}, ErrInvalid
	}
	if op.Action == "update" && (op.CPU < 1 || op.CPU > 256 || op.MemoryMB < 128 || op.MemoryMB > 2097152 || op.DiskGB < 0 || op.DiskGB > 131072) {
		return Task{}, ErrInvalid
	}
	if (op.PortLimit != nil && (*op.PortLimit < 0 || *op.PortLimit > 65535)) || (op.DomainLimit != nil && (*op.DomainLimit < 0 || *op.DomainLimit > 10000)) {
		return Task{}, ErrInvalid
	}
	i, err := s.repo.Instance(ctx, id)
	if err != nil {
		return Task{}, err
	}
	conflictInstance := i
	if expectedExpiry != nil && !sameSuspension(i, *expectedExpiry) {
		return Task{}, ErrConflict
	}
	if op.Action == "delete" && conflictInstance.ExpiryStatus == "applied" {
		conflictInstance.ExpiryStatus = ""
	}
	if err := s.instanceOperationConflict(ctx, conflictInstance); err != nil {
		return Task{}, err
	}
	if op.Action == "update" && i.State == "failed" {
		return Task{}, fmt.Errorf("%w: 实例创建失败，请先重建实例或删除实例", ErrConflict)
	}
	if op.Action == "update" && op.DiskGB < i.DiskGB {
		return Task{}, fmt.Errorf("%w: 当前数据盘为 %d GB，请填写不小于当前容量的数值", ErrConflict, i.DiskGB)
	}
	// Managed hosts preflight disk ownership and release their own NAT, web
	// and firewall rules. Keep the master claims until the final receipt.
	if op.Action == "delete" && i.ControllerHostID == 0 {
		if repository, ok := s.repo.(networkRuleRepository); ok {
			rules, err := repository.NetworkRules(ctx, id)
			if err != nil {
				return Task{}, err
			}
			for _, rule := range rules {
				task, err := s.RemoveInstanceNetworkRule(ctx, Principal{Kind: "admin"}, id, rule.ID)
				if err != nil {
					return Task{}, err
				}
				if task.State != "succeeded" {
					return Task{}, fmt.Errorf("%w: 网络规则清理尚未完成，请查看实例任务", ErrConflict)
				}
			}
			i, err = s.repo.Instance(ctx, id)
			if err != nil {
				return Task{}, err
			}
			if expectedExpiry != nil && !sameSuspension(i, *expectedExpiry) {
				return Task{}, ErrConflict
			}
		}
	}
	node, err := s.repo.Node(ctx, i.NodeID)
	if err != nil {
		return Task{}, err
	}
	if op.Action == "update" {
		options, ok := i.Network["_qz_creation_options"].(map[string]any)
		hostID, _, bindingErr := ControllerIDs(node, i)
		if bindingErr != nil {
			return Task{}, bindingErr
		}
		if !ok {
			if hostID == 0 {
				return Task{}, fmt.Errorf("%w: 实例缺少原始配置，需先补全实例参数", ErrConflict)
			}
			options = map[string]any{}
		}
		if hostID > 0 {
			copied := make(map[string]any, len(options)+1)
			for key, value := range options {
				copied[key] = value
			}
			copied["controllerHostId"] = hostID
			options = copied
		}
		node.Options = options
		if op.Configuration != nil {
			if hostID > 0 {
				current := InstanceConfiguration(i.Network)
				for key, value := range op.Configuration {
					if key == "os_size" || key == "bandwidth" {
						continue
					}
					previous, exists := current[key]
					changed := fmt.Sprint(value) != fmt.Sprint(previous)
					if !exists && value == "" {
						changed = false
					}
					if _, numeric := configurationNumbers[key]; numeric {
						changed = imageNumber(value) != imageNumber(previous)
					} else if configurationFlags[key] {
						changed = configurationFlag(value) != configurationFlag(previous)
					}
					if changed {
						return Task{}, fmt.Errorf("%w: 新控制器暂未支持修改%s", ErrInvalid, domain.FieldName(key))
					}
				}
			}
			for _, key := range []string{"vlanid1", "vlanid2", "diff_disk", "open_gpu", "mdevid", "is_nat"} {
				if value, exists := op.Configuration[key]; exists && fmt.Sprint(value) != fmt.Sprint(InstanceConfiguration(i.Network)[key]) {
					return Task{}, fmt.Errorf("%w: %s仅可在开通时设置", ErrInvalid, domain.FieldName(key))
				}
			}
			if size, exists := op.Configuration["os_size"]; exists && imageNumber(size) < imageNumber(options["os_size"]) {
				return Task{}, fmt.Errorf("%w: 系统盘仅支持扩容", ErrInvalid)
			}
			node.Options, err = configuredOptions(options, op.Configuration, op.MemoryMB)
			if err != nil {
				return Task{}, err
			}
			i.Network = ConfigurationNetwork(i.Network, node.Options, op.Configuration)
		}
	}
	return s.dispatch(ctx, Principal{Kind: "admin"}, node, i, op, false)
}
func (s *Service) dispatch(ctx context.Context, p Principal, n Node, i Instance, op Operation, create bool) (Task, error) {
	return s.dispatchWithNetworkAllocation(ctx, p, n, i, op, create, nil)
}

func (s *Service) dispatchWithNetworkAllocation(ctx context.Context, p Principal, n Node, i Instance, op Operation, create bool, allocation *NetworkAllocation) (Task, error) {
	return s.beginDispatch(ctx, p, n, i, op, create, allocation, 0)
}

func (s *Service) beginDispatch(ctx context.Context, p Principal, n Node, i Instance, op Operation, create bool, allocation *NetworkAllocation, wait time.Duration) (Task, error) {
	id, err := s.nextID(ctx)
	if err != nil {
		return Task{}, err
	}
	op.TaskID = randomID()
	now := s.Now().UTC()
	t := Task{ID: id, CallbackKey: op.TaskID, InstanceID: i.ID, Action: op.Action, State: "pending", PreviousState: i.State, NextOS: op.OS, NextOSType: op.OSType, NextCPU: op.CPU, NextMemoryMB: op.MemoryMB, NextDiskGB: op.DiskGB, NextPortLimit: op.PortLimit, NextDomainLimit: op.DomainLimit, NextFirewallEnabled: op.FirewallEnabled, RecoveryPointID: op.RecoveryPointID, RecoveryPointName: op.RecoveryPointName, CreatedAt: now, UpdatedAt: now}
	t.SourceNodeID = n.ID
	if (create && i.ControllerHostID > 0) || op.Action == "recreate" || op.Action == "reinstall" || op.Action == "create_backup" || op.Action == "restore_backup" || op.Action == "remove_backup" || op.Action == "create_snapshot" || op.Action == "restore_snapshot" || op.Action == "remove_snapshot" || op.Action == "reset_network" {
		if _, supported := s.node.(managedProvisionExecutor); supported {
			hostID, _, bindingErr := ControllerIDs(n, i)
			if bindingErr != nil {
				return Task{}, bindingErr
			}
			t.ManagedProvision = hostID > 0
		}
	}
	if op.DiscardFailedBackup && op.Action == "remove_backup" {
		t.DiscardFailedBackup = true
		t.ManagedProvision = false
	}
	if create || op.Action == "recreate" || op.Action == "reinstall" {
		t.NextSystemPassword = op.Password
	}
	if login, err := s.reinstallLoginPort(ctx, i, t); err != nil {
		return Task{}, err
	} else if login != nil {
		if err := s.node.(managedLoginPortClient).CheckLoginPort(ctx, n, i, login.Previous, login.DestinationPort); err != nil {
			return Task{}, fmt.Errorf("%w: 重装前校验登录端口失败：%s", ErrConflict, err)
		}
	}
	if op.Action == "update" && op.Configuration != nil {
		t.TargetOptions = n.Options
		t.NextNetwork = i.Network
	}
	if op.Action == "update" {
		if client, ok := s.node.(interface {
			managedProvisionExecutor
			PrepareManagedUpdate(context.Context, int64, int64, Instance, Operation) (*ManagedUpdatePlan, error)
		}); ok {
			host, vm, e := ControllerIDs(n, i)
			if e != nil {
				return Task{}, e
			}
			if host > 0 {
				probe, cancel := context.WithTimeout(ctx, 6*time.Second)
				plan, e := client.PrepareManagedUpdate(probe, host, vm, i, op)
				cancel()
				if e != nil {
					return Task{}, fmt.Errorf("%w: %s", ErrConflict, nodeTaskDiagnostic("调配前检查未通过", e))
				}
				t.ManagedProvision, t.UpdatePlan = true, plan
			}
		}
	}
	if op.Action == "create_backup" {
		t.RecoveryPointSourcePath, _ = n.Options["backup_path"].(string)
	}
	if allocation == nil {
		if err := s.repo.Begin(ctx, i, t, create, p); err != nil {
			return Task{}, err
		}
	} else {
		repo, ok := s.repo.(provisioningNetworkRepository)
		if !ok {
			return Task{}, fmt.Errorf("provisioning IP transaction unavailable")
		}
		reserved, err := repo.BeginWithNetworkAllocation(ctx, i, t, n, *allocation)
		if err != nil {
			return Task{}, err
		}
		i = reserved
	}
	if t.ManagedProvision || t.DiscardFailedBackup {
		return s.repo.Task(ctx, t.ID)
	}
	if wait > 0 && isPowerAction(op.Action) {
		type reply struct {
			task Task
			err  error
		}
		done := make(chan reply, 1)
		go func() {
			result, e := s.finishDispatch(context.WithoutCancel(ctx), n, i, op, t, create)
			done <- reply{result, e}
		}()
		select {
		case r := <-done:
			return r.task, r.err
		case <-time.After(wait):
			return s.repo.Task(ctx, t.ID)
		case <-ctx.Done():
			return Task{}, ctx.Err()
		}
	}
	return s.finishDispatch(ctx, n, i, op, t, create)
}

func (s *Service) finishDispatch(ctx context.Context, n Node, i Instance, op Operation, t Task, create bool) (Task, error) {
	timeout := 35 * time.Second
	if i.ControllerHostID > 0 && op.Action == "delete" {
		// Leave time for the response within the billing RPC's 12s budget.
		// The reconciler follows an acknowledged task past this deadline.
		timeout = 10500 * time.Millisecond
	} else if i.ControllerHostID > 0 && (op.Action == "restart" || op.Action == "stop") {
		timeout = 3 * time.Minute
	}
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	result, e := s.node.Execute(dispatchCtx, n, i, op)
	if e != nil && op.Action == "delete" && i.ControllerHostID == 0 && s.confirmInstanceDeleted(ctx, t) {
		result, e = NodeResult{State: t.PreviousState}, nil
	}
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	switch {
	case e != nil:
		var rejected interface{ Rejected() bool }
		if isPowerAction(op.Action) || errors.As(e, &rejected) && rejected.Rejected() {
			t.ReleaseReinstallQuota = op.Action == "reinstall"
			state := t.PreviousState
			if create {
				state = "failed"
			} else if op.Action == "recreate" {
				state = "failed"
			} else if op.Action == "reinstall" {
				state = "reinstall_failed"
			}
			message := nodeTaskDiagnostic("节点操作未完成", e)
			if err := s.repo.Finish(persist, t, "failed", state, message, s.Now().UTC()); err != nil && !errors.Is(err, ErrConflict) {
				return Task{}, err
			}
		} else {
			message := "节点未返回可确认的结果"
			switch op.Action {
			case "start", "stop", "poweroff", "restart", "lock", "unlock":
				message = "节点未返回可确认的电源结果"
			}
			if err := s.repo.Unknown(persist, t.ID, nodeTaskDiagnostic(message, e), s.Now().UTC()); err != nil {
				return Task{}, err
			}
		}
	case !result.Pending:
		state := result.State
		if state == "" {
			state = t.PreviousState
		}
		if err := s.repo.Finish(persist, t, "succeeded", state, "", s.Now().UTC()); err != nil && !errors.Is(err, ErrConflict) {
			return Task{}, err
		}
		if op.Action == "create" {
			s.initializeNATPorts(persist, i.ID)
		}
	}
	return s.repo.Task(persist, t.ID)
}

func nodeTaskDiagnostic(message string, err error) string {
	// Only the node adapter may provide a displayable diagnostic.
	var detail interface{ NodeDiagnostic() string }
	if errors.As(err, &detail) {
		if category := detail.NodeDiagnostic(); category != "" {
			return message + "（" + category + "）"
		}
	}
	return message
}
func (s *Service) Callback(ctx context.Context, taskID, action string, success bool) error {
	return s.CallbackMessage(ctx, taskID, action, success, "")
}
func (s *Service) CallbackMessage(ctx context.Context, taskID, action string, success bool, message string) error {
	t, e := s.repo.Task(ctx, taskID)
	if e != nil {
		return e
	}
	return s.finishCallback(ctx, t, action, success, message)
}

func (s *Service) finishCallback(ctx context.Context, t Task, action string, success bool, message string) error {
	if t.ManagedProvision && t.Action == "reinstall" {
		return ErrConflict
	}
	if action == "create" && t.Action == "recreate" {
		action = "recreate"
	}
	validAction := action == "create" || action == "recreate" || action == "reinstall" || action == "update" || action == "delete" ||
		action == "create_snapshot" || action == "restore_snapshot" || action == "remove_snapshot" ||
		action == "create_backup" || action == "restore_backup" || action == "remove_backup" || action == "migrate"
	if !validAction || t.Action != action || (action != "migrate" && s.Now().Sub(t.CreatedAt) > CallbackWindow) {
		return ErrConflict
	}
	if action == "migrate" && t.State == "cancelled" {
		return nil
	}
	if action == "delete" && t.State == "succeeded" {
		return nil
	}
	if action == "delete" && !success {
		success = s.confirmInstanceDeleted(ctx, t)
	}
	state := t.PreviousState
	result, msg := "succeeded", ""
	if success && (action == "create" || action == "recreate" || action == "reinstall" || action == "migrate") {
		state = "running"
	} else if !success {
		result, msg = "failed", "节点报告操作失败"
		if action == "create" || action == "recreate" {
			state = "failed"
		} else if action == "reinstall" {
			state = "reinstall_failed"
		} else if action == "migrate" {
			state = "migration_failed"
		}
	}
	if (!success || action == "migrate") && strings.TrimSpace(message) != "" {
		if detail := s.callbackDiagnostic(ctx, t, message); detail != "" {
			msg = detail
		}
	}
	if t.State == result {
		if action == "create" && success {
			s.initializeNATPorts(ctx, t.InstanceID)
		}
		if action == "migrate" && success {
			return s.reapplyMigratedNetworkRules(ctx, t.InstanceID)
		}
		return nil
	}
	if err := s.repo.Finish(ctx, t, result, state, msg, s.Now().UTC()); err != nil {
		return err
	}
	if action == "create" && success {
		s.initializeNATPorts(ctx, t.InstanceID)
	}
	if action == "migrate" && success {
		return s.reapplyMigratedNetworkRules(ctx, t.InstanceID)
	}
	return nil
}
func (s *Service) Tasks(ctx context.Context, p Principal, id string) ([]Task, error) {
	if id != "" {
		instance, e := s.Get(ctx, p, id)
		if e != nil {
			return nil, e
		}
		id = instance.ID
	} else if p.Kind != "admin" {
		return nil, ErrNotFound
	}
	return s.repo.Tasks(ctx, id)
}
