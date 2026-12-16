package guestservice

import (
	"errors"
	"fmt"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/trust"
)

// Register adds a verified native guest binding. The caller persists the binding
// and verifies that its native peer belongs to the intended VM.
func (s *Service) Register(binding Guest) error {
	return s.RegisterWithCredentials(binding, s.credentials)
}

// RegisterWithCredentials preserves the host leaf pinned by a guest during a CA migration.
func (s *Service) RegisterWithCredentials(binding Guest, credentials trust.Credentials) error {
	return s.register(binding, credentials, "")
}

// Renew replaces only the pin for the same verified VM and native peer.
func (s *Service) Renew(binding Guest, priorPin string) error {
	return s.register(binding, s.credentials, priorPin)
}

func (s *Service) register(binding Guest, credentials trust.Credentials, priorPin string) error {
	cfg := Config{ControlPort: 1, Guests: []Guest{binding}}
	normalized, err := cfg.bindings()
	if err != nil {
		return err
	}
	binding = normalized[0]
	tlsConfig, err := trust.Server(credentials, binding.CertSHA256)
	if err != nil {
		return fmt.Errorf("guest control credentials: %w", err)
	}
	rescueConfig := tlsConfig
	if s.rescuePort != 0 {
		rescueConfig, err = trust.RescueServer(credentials, binding.CertSHA256)
		if err != nil {
			return fmt.Errorf("guest rescue credentials: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior := s.byID[binding.ID]; prior != nil {
		if prior.config == binding {
			return nil
		}
		expected := binding
		expected.CertSHA256 = priorPin
		if priorPin == "" || prior.config != expected {
			return errors.New("guest instance already has a different binding")
		}
		// In-flight handshakes retain their original immutable entry.
		next := &entry{config: binding, tls: tlsConfig, rescueTLS: rescueConfig, status: hostv1.GuestStatus{
			Instance: hostv1.InstanceKey{ID: binding.ID, ProviderRef: binding.ProviderRef}, State: hostv1.GuestOffline,
			ReasonCode: "waiting_for_guest", ObservedAt: time.Now().UTC(),
		}}
		s.byID[binding.ID], s.byPeer[binding.Peer] = next, next
		if prior.active != nil {
			prior.active.stop()
		}
		if prior.pending != nil {
			prior.pending.stop()
		}
		return nil
	}
	if s.byPeer[binding.Peer] != nil {
		return errors.New("guest native peer is already bound")
	}
	for _, prior := range s.byID {
		if prior.config.CertSHA256 == binding.CertSHA256 {
			return errors.New("guest certificate is already bound")
		}
	}
	e := &entry{config: binding, tls: tlsConfig, rescueTLS: rescueConfig, status: hostv1.GuestStatus{
		Instance: hostv1.InstanceKey{ID: binding.ID, ProviderRef: binding.ProviderRef}, State: hostv1.GuestOffline,
		ReasonCode: "waiting_for_guest", ObservedAt: time.Now().UTC(),
	}}
	s.byID[binding.ID], s.byPeer[binding.Peer] = e, e
	return nil
}
