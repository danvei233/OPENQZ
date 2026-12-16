package hostv1

import (
	"context"
	"time"
)

type SnapshotRecord struct {
	ID          ID          `json:"id"`
	Ref         ProviderRef `json:"ref"`
	Name        string      `json:"name"`
	Consistency string      `json:"consistency"`
	CreatedAt   time.Time   `json:"createdAt"`
}

type BackupRecord struct {
	ID         ID          `json:"id"`
	Ref        ProviderRef `json:"ref"`
	StoreID    ID          `json:"storeId"`
	Name       string      `json:"name"`
	VerifiedAt *time.Time  `json:"verifiedAt,omitempty"`
	CreatedAt  time.Time   `json:"createdAt"`
}

type CreateSnapshotRequest struct {
	Mutation
	SnapshotID  ID     `json:"snapshotId"`
	Name        string `json:"name"`
	Consistency string `json:"consistency"`
}

type CreateBackupRequest struct {
	Mutation
	BackupID    ID     `json:"backupId"`
	StoreID     ID     `json:"storeId"`
	Name        string `json:"name"`
	Consistency string `json:"consistency"`
}

type Snapshot interface {
	ListSnapshots(context.Context, InstancePage) (ResultPage[SnapshotRecord], error)
	CreateSnapshot(context.Context, CreateSnapshotRequest) (Receipt, error)
	RestoreSnapshot(context.Context, ResourceMutation) (Receipt, error)
	DeleteSnapshot(context.Context, ResourceMutation) (Receipt, error)
}

type Backup interface {
	ListBackups(context.Context, InstancePage) (ResultPage[BackupRecord], error)
	CreateBackup(context.Context, CreateBackupRequest) (Receipt, error)
	VerifyBackup(context.Context, ResourceMutation) (Receipt, error)
	RestoreBackup(context.Context, ResourceMutation) (Receipt, error)
	DeleteBackup(context.Context, ResourceMutation) (Receipt, error)
}

type ConsoleRequest struct {
	Instance  InstanceKey `json:"instance"`
	SessionID ID          `json:"sessionId"`
	ExpiresAt time.Time   `json:"expiresAt"`
}

type ConsoleSession struct {
	SessionID ID          `json:"sessionId"`
	Handle    ProviderRef `json:"handle"` // Opaque; for the future relay adapter only.
	ExpiresAt time.Time   `json:"expiresAt"`
}

type VNC interface {
	OpenConsole(context.Context, ConsoleRequest) (ConsoleSession, error)
	CloseConsole(context.Context, ConsoleRequest) error
}
