package httpapi

import (
	"errors"
	"testing"
	"time"

	"openqz/internal/master"
)

func TestConsoleTicketStoreIsSingleUseAndExpires(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	target := master.ConsoleTunnelTarget{HostID: 4, InstanceID: 8, VMID: "vm-guid"}
	var tickets consoleTicketStore

	token, err := tickets.issue(target, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tickets.consume(token, now.Add(time.Second))
	if err != nil {
		t.Fatalf("consume valid ticket: %v", err)
	}
	if got != target {
		t.Fatalf("consume returned %+v, want %+v", got, target)
	}
	if _, err := tickets.consume(token, now.Add(2*time.Second)); !errors.Is(err, master.ErrUnauthorized) {
		t.Fatalf("second consume error = %v, want unauthorized", err)
	}

	expired, err := tickets.issue(target, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tickets.consume(expired, now.Add(consoleTicketLifetime)); !errors.Is(err, master.ErrUnauthorized) {
		t.Fatalf("expired ticket error = %v, want unauthorized", err)
	}
}
