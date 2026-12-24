package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"openqz/internal/master"
)

type Store struct {
	db   *gorm.DB
	seal cipher.AEAD
}
type adminRow struct {
	ID              string `gorm:"primaryKey;type:bigint;not null"`
	Username        string `gorm:"size:63;uniqueIndex;not null"`
	PasswordHash    string `gorm:"size:128"`
	DisplayName     string `gorm:"size:160"`
	Disabled        bool
	Super           bool
	RoleIDsJSON     string         `gorm:"type:text"`
	PermissionsJSON string         `gorm:"type:text"`
	ArchivedAt      gorm.DeletedAt `gorm:"index"`
	CreatedAt       *time.Time
	UpdatedAt       *time.Time
}
type roleRow struct {
	ID              string         `gorm:"primaryKey;type:bigint"`
	Name            string         `gorm:"size:100;uniqueIndex;not null"`
	Description     string         `gorm:"size:512"`
	PermissionsJSON string         `gorm:"type:text"`
	ArchivedAt      gorm.DeletedAt `gorm:"index"`
	CreatedAt       *time.Time
	UpdatedAt       *time.Time
}
type resourceRow struct {
	ID        string `gorm:"primaryKey;type:bigint"`
	Kind      string `gorm:"size:24;uniqueIndex:resource_identity;index;not null"`
	Identity  string `gorm:"size:255;uniqueIndex:resource_identity;not null"`
	DataJSON  string `gorm:"type:text;not null"`
	CreatedAt *time.Time
	UpdatedAt *time.Time
}
type nodeRow struct {
	ID          string `gorm:"primaryKey;type:bigint"`
	Name        string `gorm:"size:100;uniqueIndex;not null"`
	Type        string `gorm:"size:16"`
	URL         string `gorm:"size:512"`
	Secret      string `gorm:"type:text"`
	OptionsJSON string `gorm:"type:text"`
	CreatedAt   *time.Time
	UpdatedAt   *time.Time
}
type customerRow struct {
	ID                   string `gorm:"primaryKey;type:bigint"`
	Username             string `gorm:"size:63;uniqueIndex;not null"`
	DisplayName          string `gorm:"size:160"`
	PasswordHash         string `gorm:"size:128"`
	Disabled             bool
	DisableInstanceLogin bool
}
type sessionRow struct {
	Hash       string    `gorm:"primaryKey;size:64"`
	Kind       string    `gorm:"size:16"`
	Subject    string    `gorm:"size:63"`
	SubjectID  string    `gorm:"type:bigint;index;default:0"`
	InstanceID string    `gorm:"type:bigint;default:0"`
	ParentHash string    `gorm:"size:64;index"`
	ExpiresAt  time.Time `gorm:"index"`
}
type instanceRow struct {
	ID                            string `gorm:"primaryKey;type:bigint"`
	Name                          string `gorm:"size:63;uniqueIndex;not null"`
	Remark                        string `gorm:"size:512"`
	NodeID                        string `gorm:"type:bigint;index;not null"`
	CustomerID                    string `gorm:"type:bigint;index;default:0"`
	OS                            string `gorm:"size:160"`
	OSType                        string `gorm:"size:24"`
	State                         string `gorm:"size:32"`
	CPU, MemoryMB, DiskGB         int
	SnapshotLimit, BackupLimit    int
	PortLimit, DomainLimit        int
	ReinstallLimit                *int
	ReinstallUsed, ReinstallDay   int
	FirewallEnabled               bool
	BootMode                      string     `gorm:"size:8"`
	MountedISO                    string     `gorm:"size:255"`
	NetworkJSON                   string     `gorm:"type:text"`
	ExpiresAt                     *time.Time `gorm:"index"`
	NetworkDisabled               bool
	ExpiryStatus                  string `gorm:"size:16;index"`
	ExpiryAction                  string `gorm:"size:16"`
	ExpiryGracePeriodHours        int
	ExpiryPreviousState           string `gorm:"size:32"`
	ExpiryPreviousNetworkDisabled bool
	ExpiryDeadline                *time.Time
	ExpiryAppliedAt               *time.Time
	PanelHash                     string  `gorm:"size:128"`
	PanelPassword                 string  `gorm:"type:text"`
	SystemPassword                string  `gorm:"type:text"`
	BusyTask                      string  `gorm:"type:bigint;not null;default:0"`
	ControllerHostID              int64   `gorm:"not null;default:0;index"`
	ControllerInstanceID          int64   `gorm:"not null;default:0"`
	ControllerVMID                string  `gorm:"size:64"`
	ControllerBindingKey          *string `gorm:"size:64;uniqueIndex"`
}
type settingRow struct {
	Key       string `gorm:"primaryKey;size:63"`
	ValueJSON string `gorm:"type:text"`
}
type taskRow struct {
	BillingAction                     string  `gorm:"size:32"`
	BillingName                       string  `gorm:"size:255"`
	BillingKey                        *string `gorm:"size:64;uniqueIndex"`
	BillingDigest                     string  `gorm:"size:64"`
	ResultJSON                        string  `gorm:"type:text"`
	StartedAt                         *time.Time
	UpdatePlan                        *master.ManagedUpdatePlan `gorm:"serializer:json;type:text"`
	ID                                string                    `gorm:"primaryKey;type:bigint"`
	ManagedProvision                  bool                      `gorm:"index;not null;default:false"`
	CallbackKey                       string                    `gorm:"size:32;uniqueIndex;default:null"`
	InstanceID                        string                    `gorm:"type:bigint;index;not null"`
	Action                            string                    `gorm:"size:24"`
	State                             string                    `gorm:"size:24;index"`
	Message                           string                    `gorm:"size:1024"`
	PreviousState                     string                    `gorm:"size:32"`
	NextOS                            string                    `gorm:"size:160"`
	NextOSType                        string                    `gorm:"size:24"`
	PendingSystemSecret               string                    `gorm:"type:text"`
	RecoveryPointID                   string                    `gorm:"type:bigint;default:0"`
	RecoveryPointName                 string                    `gorm:"size:64"`
	SourceNodeID                      string                    `gorm:"type:bigint;default:0"`
	TargetNodeID                      string                    `gorm:"type:bigint;index;default:0"`
	TargetOptionsJSON                 string                    `gorm:"type:text"`
	NextNetworkJSON                   string                    `gorm:"type:text"`
	NextCPU, NextMemoryMB, NextDiskGB int
	NextPortLimit, NextDomainLimit    *int
	NextFirewallEnabled               *bool
	CreatedAt                         time.Time
	UpdatedAt                         time.Time
}

type recoveryPointRow struct {
	Label          string `gorm:"size:80"`
	ID             string `gorm:"primaryKey;type:bigint"`
	InstanceID     string `gorm:"type:bigint;index;not null"`
	Kind           string `gorm:"size:16;index"`
	Name           string `gorm:"size:64"`
	State          string `gorm:"size:16"`
	SourceNodeID   string `gorm:"type:bigint;index;default:0"`
	SourceNodeName string `gorm:"size:128"`
	SourcePath     string `gorm:"type:text"`
	CreatedAt      time.Time
}

func (recoveryPointRow) TableName() string { return "openqz_recovery_points" }

func (adminRow) TableName() string    { return "openqz_admins" }
func (roleRow) TableName() string     { return "openqz_roles" }
func (resourceRow) TableName() string { return "openqz_resources" }
func (nodeRow) TableName() string     { return "openqz_nodes" }
func (customerRow) TableName() string { return "openqz_customers" }
func (sessionRow) TableName() string  { return "openqz_sessions" }
func (instanceRow) TableName() string { return "openqz_instances" }
func (settingRow) TableName() string  { return "openqz_settings" }
func (taskRow) TableName() string     { return "openqz_tasks" }

func openConnection(driver, dsn string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, errors.New("storage key must be 32 bytes")
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	seal, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	var dialect gorm.Dialector
	switch driver {
	case "mysql":
		dialect = mysql.Open(dsn)
	case "postgres":
		// Keep the binding compatible with both the historic text schema and
		// bigint columns while domain identifiers are represented as strings.
		dialect = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	case "sqlite":
		dialect = sqlite.Open(dsn)
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	db, e := gorm.Open(dialect, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, e)
	}
	sql, e := db.DB()
	if e != nil {
		return nil, e
	}
	if driver == "sqlite" {
		sql.SetMaxOpenConns(1)
	}
	return &Store{db: db, seal: seal}, nil
}

func Open(driver, dsn string, key []byte) (*Store, error) {
	s, e := openConnection(driver, dsn, key)
	if e != nil {
		return nil, e
	}
	db := s.db
	sql, e := db.DB()
	if e != nil {
		return nil, e
	}
	legacyAdmins := db.Migrator().HasTable(&adminRow{}) && !db.Migrator().HasColumn(&adminRow{}, "Super")
	if e = s.upgradeNumericIDs(); e != nil {
		_ = sql.Close()
		return nil, e
	}
	if e = db.AutoMigrate(&adminRow{}, &roleRow{}, &resourceRow{}, &nodeRow{}, &customerRow{}, &sessionRow{}, &instanceRow{}, &settingRow{}, &taskRow{}, &auditLogRow{}, &networkPlanRow{}, &recoveryPointRow{}, &ipClaimRow{}, &networkRuleRow{}, &networkRuleClaimRow{}, &networkRuleReapplyRow{}, &monitorSampleRow{}); e != nil {
		_ = sql.Close()
		return nil, e
	}
	if e = db.Clauses(clause.OnConflict{DoNothing: true}).Create([]settingRow{
		{Key: rbacTransactionKey, ValueJSON: "{}"},
		{Key: provisioningIPTransactionKey, ValueJSON: "{}"},
	}).Error; e != nil {
		_ = sql.Close()
		return nil, e
	}
	if e = backfillNetworkRuleClaims(db); e != nil {
		_ = sql.Close()
		return nil, e
	}
	if e = backfillFailedManagedIPs(db); e != nil {
		_ = sql.Close()
		return nil, e
	}
	if legacyAdmins {
		if e = db.Model(&adminRow{}).Where("1 = 1").Update("super", true).Error; e != nil {
			_ = sql.Close()
			return nil, e
		}
	}
	return s, nil
}
func (s *Store) Close() error {
	db, e := s.db.DB()
	if e != nil {
		return e
	}
	return db.Close()
}
func translate(e error) error {
	switch {
	case errors.Is(e, gorm.ErrRecordNotFound):
		return master.ErrNotFound
	case errors.Is(e, gorm.ErrDuplicatedKey):
		return master.ErrConflict
	default:
		return e
	}
}
func changed(r *gorm.DB, zero error) error {
	if r.Error != nil {
		return translate(r.Error)
	}
	if r.RowsAffected != 1 {
		return zero
	}
	return nil
}
func mapJSON(m map[string]any) (string, error) { b, e := json.Marshal(m); return string(b), e }
func decode(raw string) map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}
func (s *Store) encrypt(id, raw string) (string, error) {
	iv := make([]byte, s.seal.NonceSize())
	if _, e := rand.Read(iv); e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(s.seal.Seal(iv, iv, []byte(raw), []byte(id))), nil
}
func (s *Store) decrypt(id, data string) (string, error) {
	b, e := base64.StdEncoding.DecodeString(data)
	if e != nil || len(b) < s.seal.NonceSize() {
		return "", errors.New("invalid encrypted node credential")
	}
	n := s.seal.NonceSize()
	p, e := s.seal.Open(nil, b[:n], b[n:], []byte(id))
	return string(p), e
}
func (s *Store) AddAdmin(ctx context.Context, name, hash string) error {
	id, err := s.AllocateID(ctx)
	if err != nil {
		return err
	}
	return translate(s.db.WithContext(ctx).Create(&adminRow{ID: id, Username: name, DisplayName: name, PasswordHash: hash, Super: true}).Error)
}
func (s *Store) HasAnyAdmin(ctx context.Context) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).Unscoped().Model(&adminRow{}).Count(&count).Error
	return count > 0, err
}
func (r nodeRow) domain() master.Node {
	return master.Node{ID: r.ID, Name: r.Name, Type: r.Type, URL: r.URL, Options: decode(r.OptionsJSON), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}
func (s *Store) AddNode(ctx context.Context, n master.Node) error {
	secret, e := s.encrypt(n.ID, n.APIKey)
	if e != nil {
		return e
	}
	opts, e := mapJSON(n.Options)
	if e != nil {
		return e
	}
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := reserveNodeEndpoint(tx, n); err != nil {
			return err
		}
		return tx.Create(&nodeRow{ID: n.ID, Name: n.Name, Type: n.Type, URL: n.URL, Secret: secret, OptionsJSON: opts}).Error
	}))
}
func (s *Store) Nodes(ctx context.Context) ([]master.Node, error) {
	var rows []struct {
		Node          nodeRow `gorm:"embedded"`
		InstanceCount int64
	}
	err := s.db.WithContext(ctx).Model(&nodeRow{}).
		Select("openqz_nodes.*, (SELECT COUNT(*) FROM openqz_instances WHERE openqz_instances.node_id = openqz_nodes.id AND COALESCE(openqz_instances.controller_host_id, 0) = 0) AS instance_count").
		Order("name").Find(&rows).Error
	out := make([]master.Node, 0, len(rows))
	for _, row := range rows {
		node := row.Node.domain()
		node.InstanceCount = &row.InstanceCount
		out = append(out, node)
	}
	return out, translate(err)
}
func (s *Store) Node(ctx context.Context, id string) (master.Node, error) {
	id, err := s.ResolveID(ctx, "node", id)
	if err != nil {
		return master.Node{}, err
	}
	var r nodeRow
	e := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if e != nil {
		return master.Node{}, translate(e)
	}
	n := r.domain()
	n.APIKey, e = s.decrypt(r.ID, r.Secret)
	return n, e
}
func (r customerRow) domain() master.Customer { return master.Customer(r) }
func (s *Store) AddCustomer(ctx context.Context, c master.Customer) error {
	r := customerRow(c)
	return translate(s.db.WithContext(ctx).Create(&r).Error)
}
func (s *Store) Customers(ctx context.Context) ([]master.Customer, error) {
	var r []customerRow
	e := s.db.WithContext(ctx).Order("username").Find(&r).Error
	out := make([]master.Customer, 0, len(r))
	for _, x := range r {
		out = append(out, x.domain())
	}
	return out, translate(e)
}
func (s *Store) Customer(ctx context.Context, id string) (master.Customer, error) {
	id, err := s.ResolveID(ctx, "customer", id)
	if err != nil {
		return master.Customer{}, err
	}
	var r customerRow
	e := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	return r.domain(), translate(e)
}
func (s *Store) CustomerByName(ctx context.Context, name string) (master.Customer, error) {
	var r customerRow
	e := s.db.WithContext(ctx).Where("username = ?", name).First(&r).Error
	return r.domain(), translate(e)
}
func (s *Store) AddSession(ctx context.Context, r master.SessionRecord) error {
	subjectID := r.Principal.ID
	if r.Principal.Kind == "admin" || r.Principal.Kind == master.AdminEmbedPrincipal {
		admin, err := s.Admin(ctx, r.Principal.ID)
		if err != nil {
			return err
		}
		subjectID = admin.ID
	}
	return translate(s.db.WithContext(ctx).Create(&sessionRow{Hash: r.Hash, Kind: r.Principal.Kind, Subject: r.Principal.ID, SubjectID: subjectID, ExpiresAt: r.ExpiresAt, InstanceID: r.Principal.InstanceID, ParentHash: r.ParentHash}).Error)
}
func (s *Store) Session(ctx context.Context, hash string) (master.SessionRecord, error) {
	var r sessionRow
	e := s.db.WithContext(ctx).Where("hash = ?", hash).First(&r).Error
	subject := r.Subject
	if r.Kind == "customer" || r.Kind == "instance" {
		subject = publicID(r.SubjectID)
	}
	return master.SessionRecord{Hash: r.Hash, Principal: master.Principal{Kind: r.Kind, ID: subject, InstanceID: publicID(r.InstanceID)}, ExpiresAt: r.ExpiresAt, ParentHash: r.ParentHash}, translate(e)
}
func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	return s.db.WithContext(ctx).Where("hash = ? OR parent_hash = ?", hash, hash).Delete(&sessionRow{}).Error
}
func (r instanceRow) domain() master.Instance {
	network := decode(r.NetworkJSON)
	return master.Instance{
		ID: r.ID, Name: r.Name, Remark: r.Remark, NodeID: r.NodeID, CustomerID: publicID(r.CustomerID), OS: r.OS, OSType: r.OSType,
		State: r.State, CPU: r.CPU, MemoryMB: r.MemoryMB, DiskGB: r.DiskGB, SnapshotLimit: r.SnapshotLimit, BackupLimit: r.BackupLimit, PortLimit: r.PortLimit, DomainLimit: r.DomainLimit, FirewallEnabled: r.FirewallEnabled, BootMode: r.BootMode, MountedISO: r.MountedISO, Network: network,
		Configuration: master.InstanceConfiguration(network), IPAddresses: master.InstanceIPAddresses(network),
		ControllerHostID: r.ControllerHostID, ControllerInstanceID: r.ControllerInstanceID, ControllerVMID: r.ControllerVMID,
		ReinstallLimit: r.ReinstallLimit, ReinstallUsed: r.ReinstallUsed, ReinstallDay: r.ReinstallDay,
		ExpiresAt: r.ExpiresAt, NetworkDisabled: r.NetworkDisabled, ExpiryStatus: r.ExpiryStatus,
		ExpiryAction: r.ExpiryAction, ExpiryGracePeriodHours: r.ExpiryGracePeriodHours,
		ExpiryPreviousState: r.ExpiryPreviousState, ExpiryPreviousNetworkDisabled: r.ExpiryPreviousNetworkDisabled,
		ExpiryDeadline:  r.ExpiryDeadline,
		ExpiryAppliedAt: r.ExpiryAppliedAt, PanelHash: r.PanelHash, BusyTask: publicID(r.BusyTask),
	}
}
func (s *Store) UpdateInstanceRemark(ctx context.Context, id, remark string) error {
	return changed(s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ?", id).Update("remark", remark), master.ErrNotFound)
}
func (s *Store) Instance(ctx context.Context, id string) (master.Instance, error) {
	id, err := s.ResolveID(ctx, "instance", id)
	if err != nil {
		return master.Instance{}, err
	}
	var r instanceRow
	e := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	return r.domain(), translate(e)
}
func (s *Store) InstanceByName(ctx context.Context, name string) (master.Instance, error) {
	var r instanceRow
	e := s.db.WithContext(ctx).Where("name = ?", name).First(&r).Error
	return r.domain(), translate(e)
}
func (s *Store) Instances(ctx context.Context, p master.Principal) ([]master.Instance, error) {
	q := s.db.WithContext(ctx).Order("name").Limit(500)
	switch p.Kind {
	case "admin":
	case "instance":
		q = q.Where("id = ?", p.ID)
	case "customer":
		if p.ID == "" {
			return nil, master.ErrUnauthorized
		}
		q = q.Where("customer_id = ?", p.ID)
	default:
		return nil, master.ErrUnauthorized
	}
	var r []instanceRow
	if err := q.Find(&r).Error; err != nil {
		return nil, translate(err)
	}
	out := make([]master.Instance, 0, len(r))
	for _, x := range r {
		out = append(out, x.domain())
	}
	if p.Kind == "admin" && len(out) > 0 {
		ids := make([]string, len(out))
		for idx, instance := range out {
			ids[idx] = instance.ID
		}
		var openings []taskRow
		if err := s.db.WithContext(ctx).Select("instance_id", "created_at").
			Where("instance_id IN ? AND action = ?", ids, "create").Order("created_at DESC").Find(&openings).Error; err != nil {
			return nil, translate(err)
		}
		byInstance := make(map[string]*time.Time, len(out))
		for _, task := range openings {
			if !task.CreatedAt.IsZero() {
				byInstance[task.InstanceID] = &task.CreatedAt
			}
		}
		for idx := range out {
			out[idx].OpenedAt = byInstance[out[idx].ID]
		}
	}
	return out, nil
}
func (s *Store) ExpirySettings(ctx context.Context) (master.ExpirySettings, error) {
	var r settingRow
	e := s.db.WithContext(ctx).First(&r, &settingRow{Key: "expiry"}).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return master.DefaultExpirySettings(), nil
	}
	if e != nil {
		return master.ExpirySettings{}, translate(e)
	}
	var settings master.ExpirySettings
	if e = json.Unmarshal([]byte(r.ValueJSON), &settings); e != nil {
		return master.ExpirySettings{}, fmt.Errorf("decode expiry settings: %w", e)
	}
	return settings, nil
}
func (s *Store) SaveExpirySettings(ctx context.Context, settings master.ExpirySettings) error {
	raw, e := json.Marshal(settings)
	if e != nil {
		return e
	}
	row := settingRow{Key: "expiry", ValueJSON: string(raw)}
	return translate(s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_json"}),
	}).Create(&row).Error)
}
func (s *Store) ExpiryCandidates(ctx context.Context, now time.Time) ([]master.Instance, error) {
	var rows []instanceRow
	err := s.db.WithContext(ctx).Where("busy_task = 0").
		Where("(expiry_status IN ? OR (expires_at <= ? AND ((COALESCE(expiry_status, '') = '' AND state IN ?) OR (expiry_status = 'applied' AND state = 'suspended' AND expiry_deadline = expires_at))))",
			[]string{"applying", "restoring"}, now, []string{"running", "stopped"}).
		Order("id").Find(&rows).Error
	out := make([]master.Instance, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.domain())
	}
	return out, translate(err)
}
func (s *Store) SetInstanceExpiry(ctx context.Context, id string, expiresAt *time.Time, restore bool) error {
	values := map[string]any{"expires_at": expiresAt}
	query := s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ?", id)
	if restore {
		values["expiry_status"] = "restoring"
		query = query.Where("busy_task = 0 AND expiry_status = ?", "applied")
		return changed(query.Updates(values), master.ErrConflict)
	}
	result := query.Where("state <> ?", "deleting").Updates(values)
	if result.Error == nil && result.RowsAffected == 0 {
		i, err := s.Instance(ctx, id)
		if err != nil {
			return err
		}
		if i.State == "deleting" {
			return master.ErrConflict
		}
	}
	return translate(result.Error)
}
func (s *Store) SetExpirySnapshot(ctx context.Context, id string, snapshot master.ExpirySnapshot) error {
	values := map[string]any{
		"expiry_status":                    snapshot.Status,
		"expiry_action":                    snapshot.Action,
		"expiry_grace_period_hours":        snapshot.GracePeriodHours,
		"expiry_previous_state":            snapshot.PreviousState,
		"expiry_previous_network_disabled": snapshot.PreviousNetworkDisabled,
		"expiry_deadline":                  snapshot.Deadline,
		"expiry_applied_at":                snapshot.AppliedAt,
	}
	if snapshot.Status == "applied" {
		values["state"] = "suspended"
		values["network_disabled"] = snapshot.NetworkDisabled
	}
	query := s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ? AND busy_task = 0", id)
	if snapshot.Status == "applying" {
		query = query.Where("COALESCE(expiry_status, '') = '' AND expires_at = ?", snapshot.Deadline)
	} else {
		query = query.Where("expiry_status = ?", "applying")
	}
	return changed(query.Updates(values), master.ErrConflict)
}
func (s *Store) ClearExpirySnapshot(ctx context.Context, id, state string, networkDisabled bool) error {
	values := map[string]any{
		"state":                            state,
		"network_disabled":                 networkDisabled,
		"expiry_status":                    "",
		"expiry_action":                    "",
		"expiry_grace_period_hours":        0,
		"expiry_previous_state":            "",
		"expiry_previous_network_disabled": false,
		"expiry_deadline":                  nil,
		"expiry_applied_at":                nil,
	}
	return changed(s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ? AND expiry_status = ?", id, "restoring").Updates(values), master.ErrConflict)
}
func (s *Store) Assign(ctx context.Context, id, cid string) error {
	db := s.db.WithContext(ctx)
	r := db.Model(&instanceRow{}).Where("id = ?", id).Update("customer_id", dbID(cid))
	if r.Error != nil {
		return translate(r.Error)
	}
	if r.RowsAffected > 0 {
		return nil
	}
	_, e := s.Instance(ctx, id)
	return e
}
func (r taskRow) domain() master.Task {
	return master.Task{UpdatePlan: r.UpdatePlan, ManagedProvision: r.ManagedProvision, ID: r.ID, CallbackKey: r.CallbackKey, InstanceID: r.InstanceID, Action: r.Action, State: r.State, Message: r.Message, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, PreviousState: r.PreviousState, NextOS: r.NextOS, NextOSType: r.NextOSType, NextCPU: r.NextCPU, NextMemoryMB: r.NextMemoryMB, NextDiskGB: r.NextDiskGB, NextPortLimit: r.NextPortLimit, NextDomainLimit: r.NextDomainLimit, NextFirewallEnabled: r.NextFirewallEnabled, RecoveryPointID: publicID(r.RecoveryPointID), RecoveryPointName: r.RecoveryPointName, SourceNodeID: publicID(r.SourceNodeID), TargetNodeID: publicID(r.TargetNodeID), TargetOptions: decode(r.TargetOptionsJSON), NextNetwork: decode(r.NextNetworkJSON)}
}
func (s *Store) Begin(ctx context.Context, i master.Instance, t master.Task, create bool, p master.Principal) error {
	return s.begin(ctx, &i, t, create, p, nil)
}

func (s *Store) begin(ctx context.Context, i *master.Instance, t master.Task, create bool, p master.Principal, allocate func(*gorm.DB) (map[string]resourceRow, error)) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if create {
			var selected map[string]resourceRow
			if allocate != nil {
				var err error
				selected, err = allocate(tx)
				if err != nil {
					return err
				}
			}
			// The business sequence normally prevents reuse. Fail closed if a
			// counter is manually rewound while old billing references still exist.
			var retired int64
			if err := tx.Model(&identityAliasRow{}).Where("kind = ? AND legacy = ?", "retired-instance", i.ID).Count(&retired).Error; err != nil {
				return err
			}
			if retired != 0 {
				return fmt.Errorf("%w: 此实例编号已永久停用，请核对主控编号计数器", master.ErrConflict)
			}
			if e := reserveInstanceIPs(tx, *i, t, selected); e != nil {
				return e
			}
			network, e := mapJSON(i.Network)
			if e != nil {
				return e
			}
			r := instanceRow{
				ID: i.ID, Name: i.Name, Remark: i.Remark, NodeID: i.NodeID, CustomerID: i.CustomerID, OS: i.OS, OSType: i.OSType,
				State: i.State, CPU: i.CPU, MemoryMB: i.MemoryMB, DiskGB: i.DiskGB, SnapshotLimit: i.SnapshotLimit, BackupLimit: i.BackupLimit, PortLimit: i.PortLimit, DomainLimit: i.DomainLimit, FirewallEnabled: i.FirewallEnabled, NetworkJSON: network,
				ReinstallLimit: i.ReinstallLimit,
				ExpiresAt:      i.ExpiresAt, NetworkDisabled: i.NetworkDisabled, PanelHash: i.PanelHash,
				PanelPassword: i.InitialPanelPassword, BusyTask: t.ID,
			}
			if i.ControllerHostID > 0 {
				key := fmt.Sprintf("%d/%d", i.ControllerHostID, i.ControllerInstanceID)
				r.ControllerHostID, r.ControllerInstanceID, r.ControllerBindingKey = i.ControllerHostID, i.ControllerInstanceID, &key
			}
			if e := tx.Create(&r).Error; e != nil {
				return e
			}
		} else {
			if t.Action == "recreate" && i.State == "failed" {
				if e := reserveInstanceIPs(tx, *i, t, nil); e != nil {
					return e
				}
			}
			expiryStatus := ""
			if t.Action == "delete" && i.ExpiryStatus == "applied" {
				expiryStatus = "applied"
			}
			q := tx.Model(&instanceRow{}).Where("id = ? AND busy_task = 0 AND state = ? AND COALESCE(expiry_status, '') = ?", i.ID, i.State, expiryStatus)
			if t.UpdatePlan != nil {
				q = q.Where("node_id = ? AND cpu = ? AND memory_mb = ? AND disk_gb = ? AND COALESCE(controller_host_id,0) = ? AND COALESCE(controller_instance_id,0) = ?", i.NodeID, i.CPU, i.MemoryMB, i.DiskGB, i.ControllerHostID, i.ControllerInstanceID)
			}
			if p.Kind == "customer" {
				q = q.Where("customer_id = ?", p.ID)
			}
			values := map[string]any{"busy_task": t.ID}
			if t.Action == "reinstall" {
				values["state"] = "reinstalling"
				day := master.ReinstallDate(t.CreatedAt)
				used := 0
				if i.ReinstallDay == day {
					used = i.ReinstallUsed
				}
				if i.ReinstallLimit != nil && used >= *i.ReinstallLimit {
					return fmt.Errorf("%w: 每天最多允许重新安装操作系统 %d 次", master.ErrConflict, *i.ReinstallLimit)
				}
				q = q.Where("COALESCE(reinstall_day, 0) = ? AND COALESCE(reinstall_used, 0) = ?", i.ReinstallDay, i.ReinstallUsed)
				values["reinstall_day"], values["reinstall_used"] = day, used+1
			}
			if t.Action == "recreate" {
				values["state"] = "recreating"
			}
			if t.Action == "delete" {
				if expiryStatus == "applied" {
					if i.ExpiresAt == nil {
						q = q.Where("expires_at IS NULL")
					} else {
						q = q.Where("expires_at = ?", i.ExpiresAt)
					}
				}
				q = q.Where("COALESCE(controller_host_id, 0) = ? AND COALESCE(controller_instance_id, 0) = ?", i.ControllerHostID, i.ControllerInstanceID)
				values["state"] = "deleting"
			}
			if t.Action == "migrate" {
				var target nodeRow
				if err := tx.Where("id = ? AND type = ?", t.TargetNodeID, "hyperv").First(&target).Error; err != nil {
					return translate(err)
				}
				values["state"] = "migrating"
			}
			if e := changed(q.Updates(values), master.ErrConflict); e != nil {
				return e
			}
			if t.Action == "update" {
				if err := validateNetworkRuleLimits(tx, i.ID, t); err != nil {
					return err
				}
			}
			if t.Action == "delete" {
				var count int64
				rules := tx.Model(&networkRuleRow{}).Where("instance_id = ?", i.ID)
				if i.ControllerHostID > 0 {
					rules = rules.Where("task_id <> 0 OR state <> 'ready' OR node_id <> ?", i.NodeID)
				}
				if err := rules.Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return master.ErrConflict
				}
			}
		}
		if t.RecoveryPointID != "" {
			kind := "snapshot"
			if t.Action == "create_backup" || t.Action == "restore_backup" || t.Action == "remove_backup" {
				kind = "backup"
			}
			if t.Action == "create_snapshot" || t.Action == "create_backup" {
				var instance instanceRow
				if err := tx.Where("id = ?", i.ID).First(&instance).Error; err != nil {
					return err
				}
				limit := instance.SnapshotLimit
				if kind == "backup" {
					limit = instance.BackupLimit
				}
				var count int64
				if err := tx.Model(&recoveryPointRow{}).Where("instance_id = ? AND kind = ? AND state IN ?", i.ID, kind, []string{"creating", "ready", "restoring", "deleting"}).Count(&count).Error; err != nil {
					return err
				}
				if count >= int64(limit) {
					return fmt.Errorf("%w: %s 数量已达上限", master.ErrConflict, kind)
				}
				var source nodeRow
				if err := tx.Where("id = ?", i.NodeID).First(&source).Error; err != nil {
					return translate(err)
				}
				point := recoveryPointRow{ID: t.RecoveryPointID, InstanceID: i.ID, Kind: kind, Name: t.RecoveryPointName, State: "creating", SourceNodeID: source.ID, SourceNodeName: source.Name, SourcePath: t.RecoveryPointSourcePath, CreatedAt: t.CreatedAt}
				if err := tx.Create(&point).Error; err != nil {
					return err
				}
			} else {
				state := "restoring"
				if t.Action == "remove_snapshot" || t.Action == "remove_backup" {
					state = "deleting"
				}
				expected := "ready"
				if t.DiscardFailedBackup && t.Action == "remove_backup" {
					expected = "failed"
				}
				q := tx.Model(&recoveryPointRow{}).Where("id = ? AND instance_id = ? AND kind = ? AND name = ? AND state = ?", t.RecoveryPointID, i.ID, kind, t.RecoveryPointName, expected)
				if err := changed(q.Update("state", state), master.ErrConflict); err != nil {
					return err
				}
			}
		}
		targetOptions, err := mapJSON(t.TargetOptions)
		if err != nil {
			return err
		}
		nextNetwork, err := mapJSON(t.NextNetwork)
		if err != nil {
			return err
		}
		row := taskRow{UpdatePlan: t.UpdatePlan, ManagedProvision: t.ManagedProvision, CallbackKey: t.CallbackKey, SourceNodeID: t.SourceNodeID, TargetNodeID: t.TargetNodeID, TargetOptionsJSON: targetOptions, NextNetworkJSON: nextNetwork, ID: t.ID, InstanceID: t.InstanceID, Action: t.Action, State: t.State, Message: t.Message, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, PreviousState: t.PreviousState, NextOS: t.NextOS, NextOSType: t.NextOSType, NextCPU: t.NextCPU, NextMemoryMB: t.NextMemoryMB, NextDiskGB: t.NextDiskGB, NextPortLimit: t.NextPortLimit, NextDomainLimit: t.NextDomainLimit, NextFirewallEnabled: t.NextFirewallEnabled, RecoveryPointID: t.RecoveryPointID, RecoveryPointName: t.RecoveryPointName}
		row.attachBilling(ctx, i.Name)
		if t.NextSystemPassword != "" {
			row.PendingSystemSecret, err = s.encrypt("task-system/"+t.ID+"/"+i.ID, t.NextSystemPassword)
			if err != nil {
				return err
			}
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if t.DiscardFailedBackup && t.Action == "remove_backup" {
			transaction := &Store{db: tx, seal: s.seal}
			return transaction.Finish(ctx, t, "succeeded", i.State, "已清理创建失败的备份记录", t.CreatedAt)
		}
		return nil
	}))
}
func (s *Store) Task(ctx context.Context, id string) (master.Task, error) {
	id, err := s.ResolveID(ctx, "task", id)
	if err != nil {
		return master.Task{}, err
	}
	var r taskRow
	e := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	return r.domain(), translate(e)
}
func (s *Store) TaskByCallbackKey(ctx context.Context, key string) (master.Task, error) {
	var row taskRow
	err := s.db.WithContext(ctx).Where("callback_key = ?", key).First(&row).Error
	return row.domain(), translate(err)
}
func (s *Store) PendingShutdowns(ctx context.Context, limit int) ([]master.Instance, error) {
	var rows []instanceRow
	err := s.db.WithContext(ctx).Model(&instanceRow{}).
		Joins("JOIN openqz_tasks AS job ON job.id = openqz_instances.busy_task").
		Joins("JOIN openqz_nodes AS node ON node.id = openqz_instances.node_id").
		Where("job.action IN ? AND job.state IN ?", []string{"start", "stop", "poweroff", "restart", "lock", "unlock"}, []string{"pending", "unknown"}).
		Order("job.created_at ASC, job.id ASC").Limit(limit).Find(&rows).Error
	result := make([]master.Instance, 0, len(rows))
	for _, row := range rows {
		result = append(result, row.domain())
	}
	return result, translate(err)
}
func (s *Store) Tasks(ctx context.Context, id string) ([]master.Task, error) {
	q := s.db.WithContext(ctx).Order("created_at desc, id desc").Limit(250)
	if id != "" {
		q = q.Where("instance_id = ?", id)
	}
	var r []taskRow
	e := q.Find(&r).Error
	out := make([]master.Task, 0, len(r))
	for _, x := range r {
		out = append(out, x.domain())
	}
	return out, translate(e)
}
func (s *Store) Unknown(ctx context.Context, id, msg string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ? AND state = ?", id, "pending").Updates(map[string]any{"state": "unknown", "message": msg, "updated_at": now}).Error
}
func (s *Store) MigrationProgress(ctx context.Context, id, msg string, now time.Time) error {
	return changed(s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ? AND action = ? AND state IN ?", id, "migrate", []string{"pending", "unknown"}).Updates(map[string]any{"message": msg, "updated_at": now}), master.ErrConflict)
}
func (s *Store) Finish(ctx context.Context, t master.Task, result, instState, msg string, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&taskRow{}).Where("id = ? AND state IN ?", t.ID, []string{"pending", "unknown"}).Updates(map[string]any{"state": result, "message": msg, "updated_at": now})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			var last taskRow
			if e := tx.Where("id = ?", t.ID).First(&last).Error; e != nil {
				return translate(e)
			}
			if last.State == result {
				return nil
			}
			return master.ErrConflict
		}
		if t.RecoveryPointID != "" {
			q := tx.Where("id = ? AND instance_id = ?", t.RecoveryPointID, t.InstanceID)
			if result == "succeeded" && (t.Action == "remove_snapshot" || t.Action == "remove_backup") {
				if err := changed(q.Delete(&recoveryPointRow{}), master.ErrConflict); err != nil {
					return err
				}
			} else {
				state := "ready"
				if result == "failed" && (t.Action == "create_snapshot" || t.Action == "create_backup") {
					state = "failed"
				}
				if err := changed(q.Model(&recoveryPointRow{}).Update("state", state), master.ErrConflict); err != nil {
					return err
				}
			}
		}
		if t.Action == "create" || t.Action == "recreate" {
			// A managed failed instance can already have a running Guest. Keep
			// its address assigned until explicit deletion or a network change.
			if err := finishInstanceIPs(tx, t, result == "succeeded" || t.ManagedProvision); err != nil {
				return err
			}
		}
		values := map[string]any{"busy_task": 0, "state": instState}
		if t.Action == "reinstall" && t.ReleaseReinstallQuota && result == "failed" {
			values["reinstall_used"] = gorm.Expr("CASE WHEN reinstall_used > 0 THEN reinstall_used - 1 ELSE 0 END")
		}
		if t.Action == "create" || t.Action == "recreate" || t.Action == "reinstall" {
			var pending taskRow
			if err := tx.Select("pending_system_secret").Where("id = ?", t.ID).Take(&pending).Error; err != nil {
				return err
			}
			if result == "succeeded" && pending.PendingSystemSecret != "" {
				password, err := s.decrypt("task-system/"+t.ID+"/"+t.InstanceID, pending.PendingSystemSecret)
				if err != nil {
					return err
				}
				values["system_password"] = password
			}
			if pending.PendingSystemSecret != "" {
				if err := tx.Model(&taskRow{}).Where("id = ?", t.ID).Update("pending_system_secret", "").Error; err != nil {
					return err
				}
			}
		}
		if result == "succeeded" && t.Action == "migrate" {
			var instance instanceRow
			if err := tx.Where("id = ?", t.InstanceID).First(&instance).Error; err != nil {
				return err
			}
			if err := migrateNetworkRuleLocations(tx, t, instance); err != nil {
				return err
			}
			network := decode(instance.NetworkJSON)
			if network == nil {
				network = map[string]any{}
			}
			network["_qz_creation_options"] = t.TargetOptions
			encoded, err := mapJSON(network)
			if err != nil {
				return err
			}
			values["node_id"], values["network_json"] = t.TargetNodeID, encoded
		}
		if result == "succeeded" && t.Action == "reinstall" {
			if t.ReinstallLoginRule != nil {
				if err := finishReinstallLoginPort(tx, t); err != nil {
					return err
				}
			}
			values["os"], values["os_type"] = t.NextOS, t.NextOSType
		}
		if result == "succeeded" && t.Action == "update" {
			values["cpu"], values["memory_mb"], values["disk_gb"] = t.NextCPU, t.NextMemoryMB, t.NextDiskGB
			if t.NextNetwork != nil {
				encoded, err := mapJSON(t.NextNetwork)
				if err != nil {
					return err
				}
				values["network_json"] = encoded
			}
			if t.NextPortLimit != nil {
				values["port_limit"] = *t.NextPortLimit
			}
			if t.NextDomainLimit != nil {
				values["domain_limit"] = *t.NextDomainLimit
			}
			if t.NextFirewallEnabled != nil {
				values["firewall_enabled"] = *t.NextFirewallEnabled
			}
		}
		if result == "succeeded" && t.Action == "delete" {
			rules := tx.Model(&networkRuleRow{}).Select("id").Where("instance_id = ?", t.InstanceID)
			if err := tx.Where("rule_id IN (?)", rules).Delete(&networkRuleClaimRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("instance_id = ?", t.InstanceID).Delete(&networkRuleRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("instance_id = ?", t.InstanceID).Delete(&ipClaimRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("instance_id = ?", t.InstanceID).Delete(&recoveryPointRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("kind = ? AND subject = ?", "instance", t.InstanceID).Delete(&sessionRow{}).Error; err != nil {
				return err
			}
			var resources []resourceRow
			if err := tx.Where("kind IN ?", ipResourceKinds).Find(&resources).Error; err != nil {
				return err
			}
			for _, resource := range resources {
				data := resource.domain()
				if data["instanceId"] != t.InstanceID {
					continue
				}
				delete(data, "id")
				data["instanceId"], data["instanceName"], data["used"] = "", "", false
				encoded, err := json.Marshal(data)
				if err != nil {
					return err
				}
				if err := tx.Model(&resourceRow{}).Where("id = ?", resource.ID).Update("data_json", string(encoded)).Error; err != nil {
					return err
				}
			}
			if err := tx.Create(&identityAliasRow{Kind: "retired-instance", Legacy: t.InstanceID}).Error; err != nil {
				return err
			}
			return changed(tx.Where("id = ? AND busy_task = ?", t.InstanceID, t.ID).Delete(&instanceRow{}), master.ErrConflict)
		}
		if err := changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", t.InstanceID, t.ID).Updates(values), master.ErrConflict); err != nil {
			return err
		}
		return recordBillingResult(tx, t)
	})
}
