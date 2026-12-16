package hostv1

import (
	"context"
	"time"
)

type StoragePool struct {
	ID        ID                `json:"id"`
	Ref       ProviderRef       `json:"ref"`
	Name      string            `json:"name"`
	FreeBytes *uint64           `json:"freeBytes,omitempty"`
	Locations []StorageLocation `json:"locations,omitempty"`
}

// StorageLocation describes an optional member of a multi-location pool.
// A provider may expose only pool-level capacity. Member capacities are not additive.
type StorageLocation struct {
	ID        ID       `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"` // ready, draining, unavailable, unknown
	FreeBytes *uint64  `json:"freeBytes,omitempty"`
	Roles     []string `json:"roles,omitempty"`
}

type Volume struct {
	ID                ID      `json:"id"`
	StoragePoolID     ID      `json:"storagePoolId"`
	StorageLocationID *ID     `json:"storageLocationId,omitempty"` // actual assignment; absent for single-location providers
	Role              string  `json:"role"`                        // system or data
	SizeBytes         uint64  `json:"sizeBytes"`
	IOPSLimit         *uint64 `json:"iopsLimit,omitempty"`
	ReadBytesSec      *uint64 `json:"readBytesSec,omitempty"`
	WriteBytesSec     *uint64 `json:"writeBytesSec,omitempty"`
}

type VolumePlan struct {
	Mutation
	Volumes []Volume `json:"volumes"`
}

type DiskPerformance struct {
	VolumeID      ID        `json:"volumeId"`
	ObservedAt    time.Time `json:"observedAt"`
	ReadIOPS      *uint64   `json:"readIops,omitempty"`
	WriteIOPS     *uint64   `json:"writeIops,omitempty"`
	ReadBytesSec  *uint64   `json:"readBytesSec,omitempty"`
	WriteBytesSec *uint64   `json:"writeBytesSec,omitempty"`
	LatencyMicros *uint64   `json:"latencyMicros,omitempty"`
}

type Storage interface {
	ListStoragePools(context.Context, Page) (ResultPage[StoragePool], error)
	ListVolumes(context.Context, InstancePage) (ResultPage[Volume], error)
	ApplyVolumes(context.Context, VolumePlan) (Receipt, error)
	GetStoragePerformance(context.Context, InstancePage) (ResultPage[DiskPerformance], error)
}

type MediaKind string

const (
	MediaImage MediaKind = "image"
	MediaISO   MediaKind = "iso"
)

type MediaItem struct {
	ID           ID          `json:"id"`
	Ref          ProviderRef `json:"ref"`
	Kind         MediaKind   `json:"kind"`
	Name         string      `json:"name"`
	Family       string      `json:"family,omitempty"`
	Architecture string      `json:"architecture"`
	BootModes    []string    `json:"bootModes,omitempty"`
	Digest       string      `json:"digest,omitempty"`
	Available    bool        `json:"available"`
}

type MediaListRequest struct {
	Page
	Kind       MediaKind `json:"kind,omitempty"`
	IfRevision string    `json:"ifRevision,omitempty"`
}

type MediaCatalog struct {
	ResultPage[MediaItem]
	Revision   string    `json:"revision"`
	ObservedAt time.Time `json:"observedAt"`
	Unchanged  bool      `json:"unchanged"`
	Stale      bool      `json:"stale"`
}

type MediaMountRequest struct {
	Mutation
	ISOID  *ID          `json:"isoId"` // nil ejects the ISO.
	ISORef *ProviderRef `json:"isoRef,omitempty"`
}

type BootOrderRequest struct {
	Mutation
	Devices []string `json:"devices"`
}

type Media interface {
	ListMedia(context.Context, MediaListRequest) (MediaCatalog, error)
	RefreshMedia(context.Context, MediaKind) (MediaCatalog, error)
	SetMountedMedia(context.Context, MediaMountRequest) (Receipt, error)
	SetBootOrder(context.Context, BootOrderRequest) (Receipt, error)
}
