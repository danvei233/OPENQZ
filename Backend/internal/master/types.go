package master

import (
	"context"
	"time"

	"openqz/domain"
)

var (
	ErrNotFound     = domain.ErrNotFound
	ErrInvalid      = domain.ErrInvalid
	ErrUnauthorized = domain.ErrUnauthorized
	ErrForbidden    = domain.ErrForbidden
	ErrConflict     = domain.ErrConflict
)

type Node struct {
	AllocationNetwork ManagedNetwork `json:"-"`
	occupiedPorts     map[int]bool
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Type              string         `json:"type"`
	URL               string         `json:"url,omitempty"`
	APIKey            string         `json:"-"`
	Options           map[string]any `json:"options,omitempty"`
	InstanceCount     *int64         `json:"instanceCount,omitempty"`
	CreatedAt         *time.Time     `json:"createdAt,omitempty"`
	UpdatedAt         *time.Time     `json:"updatedAt,omitempty"`
}
type Instance struct {
	ID                            string         `json:"id"`
	Name                          string         `json:"name"`
	Remark                        string         `json:"remark"`
	NodeID                        string         `json:"nodeId"`
	CustomerID                    string         `json:"customerId"`
	OS                            string         `json:"os"`
	OSType                        string         `json:"osType"`
	State                         string         `json:"state"`
	CPU                           int            `json:"cpu"`
	MemoryMB                      int            `json:"memoryMB"`
	DiskGB                        int            `json:"diskGB"`
	SnapshotLimit                 int            `json:"snapshotLimit"`
	BackupLimit                   int            `json:"backupLimit"`
	PortLimit                     int            `json:"portLimit"`
	DomainLimit                   int            `json:"domainLimit"`
	ReinstallLimit                *int           `json:"reinstallLimit,omitempty"`
	ReinstallUsed                 int            `json:"reinstallUsed"`
	ReinstallDay                  int            `json:"-"`
	FirewallEnabled               bool           `json:"firewallEnabled"`
	BootMode                      string         `json:"bootMode"`
	MountedISO                    string         `json:"mountedISO"`
	Network                       map[string]any `json:"-"`
	Configuration                 map[string]any `json:"configuration,omitempty"`
	StoragePoolID, NetworkID      int64          `json:"-"`
	ControllerHostID              int64          `json:"controllerHostId,omitempty"`
	ControllerInstanceID          int64          `json:"controllerInstanceId,omitempty"`
	ControllerVMID                string         `json:"-"`
	IPAddresses                   []string       `json:"ipAddresses,omitempty"`
	OpenedAt                      *time.Time     `json:"openedAt,omitempty"`
	ExpiresAt                     *time.Time     `json:"expiresAt,omitempty"`
	NetworkDisabled               bool           `json:"networkDisabled,omitempty"`
	ExpiryStatus                  string         `json:"expiryStatus,omitempty"`
	ExpiryAction                  string         `json:"expiryAction,omitempty"`
	ExpiryGracePeriodHours        int            `json:"-"`
	ExpiryPreviousState           string         `json:"-"`
	ExpiryPreviousNetworkDisabled bool           `json:"-"`
	ExpiryDeadline                *time.Time     `json:"-"`
	ExpiryAppliedAt               *time.Time     `json:"-"`
	PanelHash                     string         `json:"-"`
	InitialPanelPassword          string         `json:"-"`
	BusyTask                      string         `json:"-"`
}

// ReinstallDate is the calendar date used by the original QZ daily quota.
func ReinstallDate(at time.Time) int {
	year, month, day := at.In(time.FixedZone("Asia/Shanghai", 8*3600)).Date()
	return year*10000 + int(month)*100 + day
}

type ExpiryRule struct {
	NodeID           string     `json:"nodeId" binding:"required"`
	Enabled          bool       `json:"enabled"`
	Action           string     `json:"action" binding:"required,oneof=shutdown disconnect"`
	StopAfterDays    int        `json:"stopAfterDays"`
	DeleteAfterDays  int        `json:"deleteAfterDays"`
	DeleteFrom       *time.Time `json:"deleteFrom,omitempty"`
	GracePeriodHours int        `json:"gracePeriodHours" binding:"min=0,max=8760"`
}
type ExpirySettings struct {
	EffectiveFrom    *time.Time   `json:"effectiveFrom,omitempty"`
	Enabled          bool         `json:"enabled"`
	Action           string       `json:"action" binding:"required,oneof=shutdown disconnect"`
	StopAfterDays    int          `json:"stopAfterDays"`
	DeleteAfterDays  int          `json:"deleteAfterDays"`
	DeleteFrom       *time.Time   `json:"deleteFrom,omitempty"`
	GracePeriodHours int          `json:"gracePeriodHours" binding:"min=0,max=8760"`
	Rules            []ExpiryRule `json:"rules"`
}
type ExpirySnapshot struct {
	Status                  string
	Action                  string
	GracePeriodHours        int
	PreviousState           string
	PreviousNetworkDisabled bool
	NetworkDisabled         bool
	Deadline                time.Time
	AppliedAt               time.Time
}
type Customer struct {
	ID                   string `json:"id"`
	Username             string `json:"username"`
	DisplayName          string `json:"displayName"`
	PasswordHash         string `json:"-"`
	Disabled             bool   `json:"disabled"`
	DisableInstanceLogin bool   `json:"disableInstanceLogin"`
}

type Admin struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	DisplayName  string     `json:"displayName"`
	PasswordHash string     `json:"-"`
	Disabled     bool       `json:"disabled"`
	Super        bool       `json:"super"`
	RoleIDs      []string   `json:"roleIds"`
	Permissions  []string   `json:"permissions"`
	CreatedAt    *time.Time `json:"createdAt,omitempty"`
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	ArchivedAt   *time.Time `json:"archivedAt,omitempty"`
}

type Role struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Permissions []string   `json:"permissions"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	ArchivedAt  *time.Time `json:"archivedAt,omitempty"`
}
type Principal struct {
	Kind, ID string
	// InstanceID is set only for the delegated administrator workspace.
	InstanceID string
}
type SessionRecord struct {
	Hash       string
	Principal  Principal
	ExpiresAt  time.Time
	ParentHash string
}

// ManagedUpdatePlan pins host resource IDs before admission, so a retry cannot
// pick another disk or adapter after a partial change.
type ManagedDiskGrowth struct {
	ID   int64
	Size uint64
}
type ManagedUpdatePlan struct {
	HostID, InstanceID, AttachmentID int64
	State                            string
	Resize                           bool
	Disks                            []ManagedDiskGrowth
	BPS                              uint64
}
type Operation struct {
	UpdatePlan                           *ManagedUpdatePlan `json:"-"`
	Action, TaskID, OS, OSType, Password string
	DiscardFailedBackup                  bool `json:"-"`
	RecoveryPointID, RecoveryPointName   string
	CPU, MemoryMB, DiskGB                int
	PortLimit, DomainLimit               *int
	FirewallEnabled                      *bool
	Configuration                        map[string]any
}
type ResourceObservation struct {
	CPU, MemoryMB int
	DataGB        *int
	Bandwidth     *int
	State         string
}
type NodeResult struct {
	Observed *ResourceObservation
	Pending  bool
	State    string
}
type Task struct {
	ReinstallLoginRule                *LoginPortChange     `json:"-"`
	Observed                          *ResourceObservation `json:"-"`
	UpdatePlan                        *ManagedUpdatePlan   `json:"-"`
	ManagedProvision                  bool                 `json:"-"`
	ReleaseReinstallQuota             bool                 `json:"-"`
	DiscardFailedBackup               bool                 `json:"-"`
	ID                                string               `json:"id"`
	CallbackKey                       string               `json:"-"`
	InstanceID                        string               `json:"instanceId"`
	Action                            string               `json:"action"`
	State                             string               `json:"state"`
	Message                           string               `json:"message"`
	CreatedAt                         time.Time            `json:"createdAt"`
	UpdatedAt                         time.Time            `json:"updatedAt"`
	PreviousState, NextOS, NextOSType string
	RecoveryPointID                   string         `json:"recoveryPointId,omitempty"`
	RecoveryPointName                 string         `json:"recoveryPointName,omitempty"`
	RecoveryPointSourcePath           string         `json:"-"`
	NextSystemPassword                string         `json:"-"`
	SourceNodeID                      string         `json:"sourceNodeId,omitempty"`
	TargetNodeID                      string         `json:"targetNodeId,omitempty"`
	TargetOptions                     map[string]any `json:"-"`
	NextNetwork                       map[string]any `json:"-"`
	NextCPU, NextMemoryMB, NextDiskGB int
	NextPortLimit, NextDomainLimit    *int
	NextFirewallEnabled               *bool
}

type RecoveryPoint struct {
	Label          string    `json:"label,omitempty"`
	ID             string    `json:"id"`
	InstanceID     string    `json:"instanceId"`
	Kind           string    `json:"kind"`
	Name           string    `json:"name"`
	State          string    `json:"state"`
	SourceNodeID   string    `json:"sourceNodeId"`
	SourceNodeName string    `json:"sourceNodeName"`
	SourcePath     string    `json:"sourcePath"`
	CreatedAt      time.Time `json:"createdAt"`
}

type MigrationNodeClient interface {
	Migrate(context.Context, Node, Node, Instance, Operation) (NodeResult, error)
	CancelMigration(context.Context, Node, Node, Instance, string) error
}

type NodeClient interface {
	Execute(context.Context, Node, Instance, Operation) (NodeResult, error)
}

type RBACRepository interface {
	AddAdmin(context.Context, string, string) error
	HasAnyAdmin(context.Context) (bool, error)
	ChangeAdminPassword(context.Context, string, string, string) error
	Admin(context.Context, string) (Admin, error)
	Admins(context.Context) ([]Admin, error)
	ArchivedAdmin(context.Context, string) (Admin, error)
	ArchivedAdmins(context.Context) ([]Admin, error)
	SaveAdmin(context.Context, Admin, bool) error
	DeleteAdmin(context.Context, string) error
	RestoreAdmin(context.Context, string) error
	PurgeAdmin(context.Context, string) error
	Role(context.Context, string) (Role, error)
	Roles(context.Context) ([]Role, error)
	ArchivedRole(context.Context, string) (Role, error)
	ArchivedRoles(context.Context) ([]Role, error)
	SaveRole(context.Context, Role, bool) error
	DeleteRole(context.Context, string) error
	RestoreRole(context.Context, string) error
	PurgeRole(context.Context, string) error
	AddSession(context.Context, SessionRecord) error
}

type Repository interface {
	RBACRepository
	WithRBACTransaction(context.Context, func(RBACRepository) error) error
	AddAdminEmbedSession(context.Context, SessionRecord, time.Time) error
	AddAuditLog(context.Context, AuditLog) error
	AuditLogs(context.Context, string, int, int) ([]AuditLog, error)
	ClearAuditLogs(context.Context) error
	SiteSettings(context.Context) (SiteSettings, error)
	SaveSiteSettings(context.Context, SiteSettings) error
	AddNode(context.Context, Node) error
	Nodes(context.Context) ([]Node, error)
	Node(context.Context, string) (Node, error)
	UpdateNode(context.Context, Node) error
	DeleteNode(context.Context, string) error
	AddCustomer(context.Context, Customer) error
	Customers(context.Context) ([]Customer, error)
	Customer(context.Context, string) (Customer, error)
	CustomerByName(context.Context, string) (Customer, error)
	UpdateCustomer(context.Context, Customer) error
	DeleteCustomer(context.Context, string) error
	Resources(context.Context, string) ([]map[string]any, error)
	Resource(context.Context, string, string) (map[string]any, error)
	SaveResource(context.Context, string, string, map[string]any, bool) error
	DeleteResource(context.Context, string, string) error
	BatchResources(context.Context, string, []map[string]any) error
	Session(context.Context, string) (SessionRecord, error)
	DeleteSession(context.Context, string) error
	Instance(context.Context, string) (Instance, error)
	UpdateInstanceRemark(context.Context, string, string) error
	InstanceByName(context.Context, string) (Instance, error)
	Instances(context.Context, Principal) ([]Instance, error)
	ExpiryCandidates(context.Context, time.Time) ([]Instance, error)
	ExpirySettings(context.Context) (ExpirySettings, error)
	SaveExpirySettings(context.Context, ExpirySettings) error
	SetInstanceExpiry(context.Context, string, *time.Time, bool) error
	SetExpirySnapshot(context.Context, string, ExpirySnapshot) error
	ClearExpirySnapshot(context.Context, string, string, bool) error
	Assign(context.Context, string, string) error
	Begin(context.Context, Instance, Task, bool, Principal) error
	Task(context.Context, string) (Task, error)
	Tasks(context.Context, string) ([]Task, error)
	RecoveryPoints(context.Context, string, string) ([]RecoveryPoint, error)
	RecoveryPoint(context.Context, string, string, string) (RecoveryPoint, error)
	SetRecoveryLabel(context.Context, RecoveryPoint, string) error
	SetRecoveryPointLimits(context.Context, string, int, int, *int) error
	Unknown(context.Context, string, string, time.Time) error
	MigrationProgress(context.Context, string, string, time.Time) error
	Finish(context.Context, Task, string, string, string, time.Time) error
}
