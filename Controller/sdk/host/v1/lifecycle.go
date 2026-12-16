package hostv1

import (
	"context"
	"time"
)

type VMState string

const (
	VMRunning VMState = "running"
	VMStopped VMState = "stopped"
	VMPaused  VMState = "paused"
	VMUnknown VMState = "unknown"
)

type PowerAction string

const (
	PowerStart      PowerAction = "start"
	PowerShutdown   PowerAction = "shutdown"
	PowerReboot     PowerAction = "reboot"
	PowerForceOff   PowerAction = "force_off"
	PowerForceReset PowerAction = "force_reset"
)

type VMResources struct {
	CPU           int    `json:"cpu"`
	MemoryBytes   uint64 `json:"memoryBytes"`
	SystemBytes   uint64 `json:"systemBytes"`
	DataBytes     uint64 `json:"dataBytes"`
	EgressBitsSec uint64 `json:"egressBitsSec"`
}

type Instance struct {
	Key        InstanceKey `json:"key"`
	Name       string      `json:"name"`
	State      VMState     `json:"state"`
	Resources  VMResources `json:"resources"`
	ImageID    ID          `json:"imageId,omitempty"`
	Revision   int64       `json:"revision"`
	ObservedAt time.Time   `json:"observedAt"`
}

type CreateInstanceRequest struct {
	Mutation
	Name          string      `json:"name"`
	Resources     VMResources `json:"resources"`
	ImageID       ID          `json:"imageId"`
	ImageRef      ProviderRef `json:"imageRef"`
	StoragePoolID ID          `json:"storagePoolId"`
	GuestPassword SecretRef   `json:"guestPassword,omitempty"`
}

type UpdateInstanceRequest struct {
	Mutation
	Name      *string      `json:"name,omitempty"`
	Resources *VMResources `json:"resources,omitempty"`
}

type PowerRequest struct {
	Mutation
	Action PowerAction `json:"action"`
}

type ReinstallRequest struct {
	Mutation
	ImageID       ID          `json:"imageId"`
	ImageRef      ProviderRef `json:"imageRef"`
	GuestPassword SecretRef   `json:"guestPassword,omitempty"`
}

type GuestPasswordRequest struct {
	Mutation
	Username string    `json:"username"`
	Password SecretRef `json:"password"`
}

// CapacityMeasure uses nil for an unavailable observation or an unset quota.
// A pointer to zero is a reported or configured zero.
type CapacityMeasure struct {
	Physical        *uint64 `json:"physical,omitempty"`
	ProviderCeiling *uint64 `json:"providerCeiling,omitempty"`
	Allocated       *uint64 `json:"allocated,omitempty"`
	Reserved        *uint64 `json:"reserved,omitempty"`
	AdminLimit      *uint64 `json:"adminLimit,omitempty"`
	EffectiveLimit  *uint64 `json:"effectiveLimit,omitempty"`
	Source          string  `json:"source"`
}

type Capacity struct {
	ObservedAt    time.Time              `json:"observedAt"`
	Instances     CapacityMeasure        `json:"instances"`
	CPU           CapacityMeasure        `json:"cpu"`
	MemoryBytes   CapacityMeasure        `json:"memoryBytes"`
	StorageBytes  map[ID]CapacityMeasure `json:"storageBytes"`
	EgressBitsSec CapacityMeasure        `json:"egressBitsSec"`
}

type CapacityQuery struct {
	Fresh bool `json:"fresh"`
}

type Lifecycle interface {
	ListInstances(context.Context, Page) (ResultPage[Instance], error)
	GetInstance(context.Context, InstanceQuery) (Instance, error)
	UpdateInstance(context.Context, UpdateInstanceRequest) (Receipt, error)
	PowerInstance(context.Context, PowerRequest) (Receipt, error)
	ReinstallInstance(context.Context, ReinstallRequest) (Receipt, error)
	SetGuestPassword(context.Context, GuestPasswordRequest) (Receipt, error)
	GetCapacity(context.Context, CapacityQuery) (Capacity, error)
}

// Provisioning is an optional provider. Base lifecycle discovery and
// management of existing VMs do not require it.
type Provisioning interface {
	CreateInstance(context.Context, CreateInstanceRequest) (Receipt, error)
	DeleteInstance(context.Context, Mutation) (Receipt, error)
}
