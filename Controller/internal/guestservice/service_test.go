package guestservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/session"
)

func statusFixture() (*Service, *entry, hostv1.GuestScope, hostv1.GuestStatusReader) {
	scope := hostv1.GuestScope{Instance: hostv1.InstanceKey{ID: 24, ProviderRef: "vm-24"}, Grant: "test-grant"}
	e := &entry{
		config: Guest{ID: scope.Instance.ID, ProviderRef: scope.Instance.ProviderRef},
		status: hostv1.GuestStatus{Instance: scope.Instance, State: hostv1.GuestOffline},
	}
	s := &Service{byID: map[hostv1.ID]*entry{e.config.ID: e}, epoch: newEpoch()}
	return s, e, scope, s.StatusReader(func(_ context.Context, actual hostv1.GuestScope, action StatusAction) error {
		if actual != scope || (action != StatusGet && action != StatusEvents) {
			return ErrStatusDenied
		}
		return nil
	})
}

func newControl(t *testing.T) (*control, net.Conn) {
	t.Helper()
	conn, peer := net.Pipe()
	t.Cleanup(func() { _ = conn.Close(); _ = peer.Close() })
	return &control{Conn: conn}, peer
}

func TestControlReplacementIsolatesOldConnection(t *testing.T) {
	ctx := t.Context()
	s, e, scope, reader := statusFixture()
	old, oldPeer := newControl(t)
	candidate, _ := newControl(t)
	next, _ := newControl(t)
	initial, err := reader.ReadStatusEvents(ctx, scope, hostv1.Page{})
	if err != nil || !initial.Reset || len(initial.Status) != 1 || initial.Status[0].State != hostv1.GuestOffline {
		t.Fatalf("initial snapshot = %+v, %v", initial, err)
	}
	if !s.reserve(e, old) {
		t.Fatal("initial connection rejected")
	}
	env := &hostv1.GuestEnvironment{AgentVersion: "first", Capabilities: []string{"agent.info"}}
	if err := s.activate(ctx, e, old, env); err != nil {
		t.Fatal(err)
	}
	if !s.reserve(e, candidate) || s.reserve(e, next) {
		t.Fatal("expected only one concurrent handshake per instance")
	}
	s.disconnect(ctx, e, candidate, session.ErrAuthentication)
	got, err := reader.GetStatus(ctx, scope)
	if err != nil || got.State != hostv1.GuestOnline || got.Generation != 1 || got.Environment.AgentVersion != "first" {
		t.Fatalf("a rejected candidate changed the active guest: %+v, %v", got, err)
	}
	if !s.reserve(e, next) {
		t.Fatal("replacement connection rejected")
	}
	env = &hostv1.GuestEnvironment{AgentVersion: "second", Capabilities: []string{"agent.info"}}
	if err := s.activate(ctx, e, next, env); err != nil {
		t.Fatal(err)
	}
	_ = oldPeer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := oldPeer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected superseded connection to close, got %v", err)
	}
	before, err := reader.GetStatus(ctx, scope)
	if err != nil || before.LastSeenAt == nil {
		t.Fatalf("missing active heartbeat: %+v, %v", before, err)
	}
	s.heartbeat(e, old)
	afterStale, err := reader.GetStatus(ctx, scope)
	if err != nil || !afterStale.LastSeenAt.Equal(*before.LastSeenAt) {
		t.Fatalf("inactive connection updated heartbeat: %+v, %v", afterStale, err)
	}
	if s.disconnect(ctx, e, old, errors.New("stale disconnect")) {
		t.Fatal("stale disconnect accepted")
	}
	s.heartbeat(e, next)
	got, err = reader.GetStatus(ctx, scope)
	if err != nil || got.State != hostv1.GuestOnline || got.Generation != 2 || got.LastSeenAt.Before(*before.LastSeenAt) {
		t.Fatalf("unexpected active state: %+v, %v", got, err)
	}
	got.Environment.Capabilities[0] = "changed by caller"
	s.disconnect(ctx, e, next, errors.New("link lost"))

	cursor := initial.NextCursor
	want := []hostv1.GuestConnectionState{hostv1.GuestConnecting, hostv1.GuestOnline, hostv1.GuestOnline, hostv1.GuestOffline}
	for i, state := range want {
		page, err := reader.ReadStatusEvents(ctx, scope, hostv1.Page{Cursor: cursor, Limit: 1})
		if err != nil || page.Reset || len(page.Status) != 1 || page.Status[0].State != state {
			t.Fatalf("event %d = %+v, %v; want %s", i, page, err, state)
		}
		if i >= 1 && page.Status[0].Environment.Capabilities[0] != "agent.info" {
			t.Fatal("a copy of the status was able to mutate its history")
		}
		cursor = page.NextCursor
	}
	page, err := reader.ReadStatusEvents(ctx, scope, hostv1.Page{Cursor: cursor})
	if err != nil || page.Reset || page.NextCursor != cursor || len(page.Status) != 0 {
		t.Fatalf("unexpected extra events: %+v, %v", page, err)
	}
}

func TestStatusAuthorizationAndCursorReset(t *testing.T) {
	ctx := t.Context()
	s, e, scope, reader := statusFixture()
	if _, err := s.StatusReader(nil).GetStatus(ctx, scope); !errors.Is(err, ErrStatusDenied) {
		t.Fatalf("missing authorizer: %v", err)
	}
	forged := scope
	forged.Instance.ID++
	if _, err := reader.ReadStatusEvents(ctx, forged, hostv1.Page{}); !errors.Is(err, ErrStatusDenied) {
		t.Fatalf("cross-instance read: %v", err)
	}
	getOnly := s.StatusReader(func(_ context.Context, _ hostv1.GuestScope, action StatusAction) error {
		if action != StatusGet {
			return ErrStatusDenied
		}
		return nil
	})
	if _, err := getOnly.ReadStatusEvents(ctx, scope, hostv1.Page{}); !errors.Is(err, ErrStatusDenied) {
		t.Fatalf("grant reused for another operation: %v", err)
	}
	initial, err := reader.ReadStatusEvents(ctx, scope, hostv1.Page{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range statusHistorySize + 1 {
		e.transition(hostv1.GuestOffline, fmt.Sprintf("event-%d", i))
	}
	page, err := reader.ReadStatusEvents(ctx, scope, hostv1.Page{Cursor: initial.NextCursor})
	if err != nil || !page.Reset || len(page.Status) != 1 || page.Status[0].ReasonCode != "event-64" {
		t.Fatalf("expired cursor did not return current state: %+v, %v", page, err)
	}
	s.epoch = newEpoch()
	page, err = reader.ReadStatusEvents(ctx, scope, hostv1.Page{Cursor: page.NextCursor})
	if err != nil || !page.Reset {
		t.Fatalf("a cursor from a previous service instance remained valid: %+v, %v", page, err)
	}
}

func TestFileHandshakeWaitsForItsOwnControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	s, e, _, _ := statusFixture()
	old, _ := newControl(t)
	pending, _ := newControl(t)
	id1, id2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	env := &hostv1.GuestEnvironment{Capabilities: []string{"file.channel"}}
	if !s.reserve(e, old) {
		t.Fatal("could not reserve initial control")
	}
	s.offerFile(e, old, id1)
	if err := s.activate(ctx, e, old, env); err != nil {
		t.Fatal(err)
	}
	if !s.reserve(e, pending) {
		t.Fatal("could not reserve replacement control")
	}
	s.offerFile(e, pending, id2)
	if got := s.fileControl(ctx, e, id1); got != old {
		t.Fatalf("current file request matched a different control: %p", got)
	}
	got := make(chan *control, 1)
	go func() { got <- s.fileControl(ctx, e, id2) }()
	select {
	case <-got:
		t.Fatal("file handshake returned before its control was authenticated")
	case <-time.After(20 * time.Millisecond):
	}
	if err := s.activate(ctx, e, pending, env); err != nil {
		t.Fatal(err)
	}
	if result := <-got; result != pending {
		t.Fatalf("file handshake did not follow its replacement control: %p", result)
	}
}
