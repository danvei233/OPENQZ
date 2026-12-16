// Package hostv1 defines the draft v1 contracts shared by the controller and
// its providers. The OPENICE transport adapter and concrete providers follow
// these interfaces in later phases.
package hostv1

import "time"

// ID is allocated by OpenQZ. ProviderRef is opaque and scoped to a provider
// and host; it is never used as a business ID.
type ID int64
type ProviderRef string
type SecretRef string

type Capability string

const (
	CapLifecycle    Capability = "lifecycle.v1"
	CapProvisioning Capability = "provisioning.v1"
	CapNetwork      Capability = "network.v1"
	CapStorage      Capability = "storage.v1"
	CapMedia        Capability = "media.v1"
	CapSnapshot     Capability = "snapshot.v1"
	CapBackup       Capability = "backup.v1"
	CapPortMapping  Capability = "port-mapping.v1"
	CapWebSite      Capability = "web-site.v1"
	CapVNC          Capability = "vnc.v1"
	CapGuest        Capability = "guest-service.v1"
)

type CapabilityStatus struct {
	Contract         Capability `json:"contract"`
	Provider         string     `json:"provider"`
	ProviderVersion  string     `json:"providerVersion"`
	Features         []string   `json:"features"`
	Available        bool       `json:"available"`
	UnavailableCode  string     `json:"unavailableCode,omitempty"`
	InventorySegment string     `json:"inventorySegment,omitempty"`
}

type InstanceKey struct {
	ID          ID          `json:"id"`
	ProviderRef ProviderRef `json:"providerRef,omitempty"`
}

type Mutation struct {
	TaskID           ID          `json:"taskId"`
	Instance         InstanceKey `json:"instance"`
	ExpectedRevision *int64      `json:"expectedRevision,omitempty"`
	Deadline         time.Time   `json:"deadline"`
}

type TaskState string

const (
	TaskAccepted     TaskState = "accepted"
	TaskRunning      TaskState = "running"
	TaskSucceeded    TaskState = "succeeded"
	TaskFailed       TaskState = "failed"
	TaskCancelled    TaskState = "cancelled"
	TaskReconciling  TaskState = "reconciling"
	TaskNotDelivered TaskState = "not_delivered"
	TaskUnobserved   TaskState = "result_unavailable"
)

type ErrorCode string

const (
	ErrUnsupported      ErrorCode = "unsupported"
	ErrInvalid          ErrorCode = "invalid"
	ErrConflict         ErrorCode = "conflict"
	ErrNotFound         ErrorCode = "not_found"
	ErrCapacity         ErrorCode = "capacity_exceeded"
	ErrPermissionDenied ErrorCode = "permission_denied"
	ErrProviderOffline  ErrorCode = "provider_unavailable"
	ErrDeadline         ErrorCode = "deadline_exceeded"
	ErrResultUnknown    ErrorCode = "outcome_unknown"
)

type OperationError struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	Retryable bool      `json:"retryable"`
}

// Receipt.Seq is a monotonic per-task event cursor. An accepted receipt
// follows durable recording; a succeeded receipt includes the verified
// effect or leads to a query of the observed inventory revision.
type Receipt struct {
	TaskID           ID              `json:"taskId"`
	Seq              int64           `json:"seq"`
	State            TaskState       `json:"state"`
	ProviderJob      ProviderRef     `json:"providerJob,omitempty"`
	ObservedRevision *int64          `json:"observedRevision,omitempty"`
	Error            *OperationError `json:"error,omitempty"`
	At               time.Time       `json:"at"`
}

type Page struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}

type ResultPage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type InstanceQuery struct {
	Instance InstanceKey `json:"instance"`
	Fresh    bool        `json:"fresh"`
}

type InstancePage struct {
	Instance InstanceKey `json:"instance"`
	Page
}

type ProbeSample struct {
	ObservedAt      time.Time   `json:"observedAt"`
	UptimeSeconds   *uint64     `json:"uptimeSeconds,omitempty"`
	CPUMilliPercent *uint32     `json:"cpuMilliPercent,omitempty"`
	MemoryUsedBytes *uint64     `json:"memoryUsedBytes,omitempty"`
	MemoryMaxBytes  *uint64     `json:"memoryMaxBytes,omitempty"`
	Disks           []DiskProbe `json:"disks,omitempty"`
	Interfaces      []LinkProbe `json:"interfaces,omitempty"`
	Unavailable     []string    `json:"unavailable,omitempty"`
}

type DiskProbe struct {
	Name          string  `json:"name"`
	UsedBytes     *uint64 `json:"usedBytes,omitempty"`
	TotalBytes    *uint64 `json:"totalBytes,omitempty"`
	ReadBytesSec  *uint64 `json:"readBytesSec,omitempty"`
	WriteBytesSec *uint64 `json:"writeBytesSec,omitempty"`
}

type LinkProbe struct {
	Name       string  `json:"name"`
	RxBytesSec *uint64 `json:"rxBytesSec,omitempty"`
	TxBytesSec *uint64 `json:"txBytesSec,omitempty"`
}
