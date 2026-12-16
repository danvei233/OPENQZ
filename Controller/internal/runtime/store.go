package runtime

import "context"

// Record is the state the runtime restores when it discovers a plugin again.
type Record struct {
	ID              uint
	Package         string
	Enabled         bool
	Config          string
	Switches        string
	ApprovedArchive string
	Pinned          bool
	LogoDigest      string
}

type Store interface {
	LoadOrCreate(ctx context.Context, defaults Record) (Record, error)
	SetConfig(ctx context.Context, id uint, config string) error
	SetPinned(ctx context.Context, id uint, pinned bool) error
	SetLogo(ctx context.Context, id uint, digest string) error
	SetSwitches(ctx context.Context, id uint, switches string) error
	Transaction(ctx context.Context, fn func(StateTx) error) error
}

// StateTx updates the whole set of plugins affected by a lifecycle operation.
type StateTx interface {
	Enable(id uint, approvedArchive string) error
	Disable(id uint) error
}
