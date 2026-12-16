package guestservice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

const (
	statusHistorySize = 64
	defaultPageSize   = 20
)

var (
	ErrStatusDenied   = domain.ErrGuestStatusDenied
	ErrStatusNotFound = domain.ErrGuestNotFound
	ErrStatusPage     = domain.ErrGuestPage
)

type StatusAction string

const (
	StatusGet    StatusAction = hostv1.GuestStatusGet
	StatusEvents StatusAction = hostv1.GuestStatusEvents
)

// StatusAuthorizer must validate the grant against the authenticated caller,
// requested instance and action. The callback receives context supplied by a
// trusted caller; it belongs in the controller, outside the plugin process.
type StatusAuthorizer func(context.Context, hostv1.GuestScope, StatusAction) error

type statusReader struct {
	service   *Service
	authorize StatusAuthorizer
}

// StatusReader exposes only scoped status and always requires authorization.
func (s *Service) StatusReader(authorize StatusAuthorizer) hostv1.GuestStatusReader {
	return &statusReader{service: s, authorize: authorize}
}

func (r *statusReader) check(ctx context.Context, scope hostv1.GuestScope, action StatusAction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.authorize == nil || scope.Instance.ID <= 0 || scope.Grant == "" {
		return ErrStatusDenied
	}
	err := r.authorize(ctx, scope, action)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return ErrStatusDenied
	}
	return nil
}

// find is used under the service lock, after authorization.
func (r *statusReader) find(key hostv1.InstanceKey) (*entry, error) {
	e := r.service.byID[key.ID]
	if e == nil || (key.ProviderRef != "" && key.ProviderRef != e.config.ProviderRef) {
		return nil, ErrStatusNotFound
	}
	return e, nil
}

func (r *statusReader) GetStatus(ctx context.Context, scope hostv1.GuestScope) (hostv1.GuestStatus, error) {
	if err := r.check(ctx, scope, StatusGet); err != nil {
		return hostv1.GuestStatus{}, err
	}
	r.service.mu.RLock()
	defer r.service.mu.RUnlock()
	e, err := r.find(scope.Instance)
	if err != nil {
		return hostv1.GuestStatus{}, err
	}
	return cloneStatus(e.status), nil
}

func (r *statusReader) ReadStatusEvents(ctx context.Context, scope hostv1.GuestScope, page hostv1.Page) (hostv1.GuestStatusPage, error) {
	if err := r.check(ctx, scope, StatusEvents); err != nil {
		return hostv1.GuestStatusPage{}, err
	}
	if page.Limit < 0 || page.Limit > statusHistorySize {
		return hostv1.GuestStatusPage{}, ErrStatusPage
	}
	if page.Limit == 0 {
		page.Limit = defaultPageSize
	}
	r.service.mu.RLock()
	defer r.service.mu.RUnlock()
	e, err := r.find(scope.Instance)
	if err != nil {
		return hostv1.GuestStatusPage{}, err
	}
	prefix := r.service.epoch + ":" + strconv.FormatInt(int64(e.config.ID), 10) + ":"
	value, matching := strings.CutPrefix(page.Cursor, prefix)
	seq, parseErr := strconv.ParseUint(value, 10, 64)
	events := &e.events
	if !matching || parseErr != nil || seq > events.seq || events.seq-seq > statusHistorySize {
		return hostv1.GuestStatusPage{
			Status:     []hostv1.GuestStatus{cloneStatus(e.status)},
			NextCursor: prefix + strconv.FormatUint(events.seq, 10),
			Reset:      true,
		}, nil
	}
	count := min(uint64(page.Limit), events.seq-seq)
	out := hostv1.GuestStatusPage{Status: make([]hostv1.GuestStatus, 0, count)}
	for i := uint64(0); i < count; i++ {
		out.Status = append(out.Status, cloneStatus(events.items[(seq+i)%statusHistorySize]))
	}
	out.NextCursor = prefix + strconv.FormatUint(seq+count, 10)
	return out, nil
}

type statusJournal struct {
	seq   uint64
	items [statusHistorySize]hostv1.GuestStatus
}

func (e *entry) transition(state hostv1.GuestConnectionState, reason string) {
	e.status.State, e.status.ReasonCode = state, reason
	e.status.ObservedAt = time.Now().UTC()
	e.events.items[e.events.seq%statusHistorySize] = e.status
	e.events.seq++
}

func (e *entry) seen() {
	now := time.Now().UTC()
	e.status.LastSeenAt, e.status.ObservedAt = &now, now
}

func cloneStatus(status hostv1.GuestStatus) hostv1.GuestStatus {
	if status.LastSeenAt != nil {
		last := *status.LastSeenAt
		status.LastSeenAt = &last
	}
	if status.Environment != nil {
		env := *status.Environment
		env.Shells = append([]string(nil), env.Shells...)
		env.Capabilities = append([]string(nil), env.Capabilities...)
		status.Environment = &env
	}
	return status
}

func newEpoch() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // Go's crypto/rand terminates on entropy failure.
	return hex.EncodeToString(b[:])
}
