package hyperv

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"openqz/controller/internal/guestservice"
	host "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/enrollment"

	"openqz/domain"
)

type guestEnrollment struct {
	HostID           host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID       host.ID `gorm:"primaryKey;autoIncrement:false"`
	Peer             string
	ProviderRef      string
	Transport        string
	CertSHA256       string
	CSRKeySHA256     string
	CertificatePEM   string
	ReinstallPending bool
}

func (l *Ledger) guestEnrollments(ctx context.Context) ([]guestservice.Guest, error) {
	var rows []guestEnrollment
	if err := l.db.WithContext(ctx).Where("host_id = ?", l.hostID).Find(&rows).Error; err != nil {
		return nil, err
	}
	guests := make([]guestservice.Guest, 0, len(rows))
	for _, row := range rows {
		guests = append(guests, guestservice.Guest{ID: row.InstanceID, Peer: row.Peer, ProviderRef: host.ProviderRef(row.ProviderRef), Transport: host.GuestTransport(row.Transport), CertSHA256: row.CertSHA256})
	}
	return guests, nil
}

// RegisterGuest binds a verified certificate to the recorded Hyper-V VM identity.
func (n NativeGuest) RegisterGuest(ctx context.Context, guest guestservice.Guest) error {
	if n.service == nil || n.ledger == nil {
		return domain.ErrGuestOffline
	}
	n.ledger.enrollMu.Lock()
	defer n.ledger.enrollMu.Unlock()
	return n.registerGuestLocked(ctx, guest)
}

func (n NativeGuest) registerGuestLocked(ctx context.Context, guest guestservice.Guest) error {
	s := &Service{Config: n.config, Ledger: n.ledger}
	binding, err := s.binding(ctx, guest.ID)
	if err != nil {
		return err
	}
	if !n.config.matchesPeer(binding, guest.Peer) || binding.Key().ProviderRef != guest.ProviderRef {
		return fmt.Errorf("native peer does not match VM %d", guest.ID)
	}
	if guest.Transport != n.config.guestTransport() {
		return domain.ErrGuestBindingMismatch
	}
	pin, err := hex.DecodeString(guest.CertSHA256)
	if err != nil || len(pin) != 32 {
		return errors.New("guest certificate fingerprint must contain 64 hexadecimal digits")
	}
	row := guestEnrollment{HostID: n.config.HostID, InstanceID: guest.ID, Peer: guest.Peer, ProviderRef: string(guest.ProviderRef), Transport: string(guest.Transport), CertSHA256: hex.EncodeToString(pin)}
	db := n.ledger.db.WithContext(ctx)
	var existing guestEnrollment
	err = db.Where("host_id = ? AND instance_id = ?", row.HostID, row.InstanceID).Take(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err = db.Create(&row).Error; err != nil {
			return err
		}
		if err = n.service.Register(guest); err != nil {
			if cleanupErr := db.Delete(&row).Error; cleanupErr != nil {
				return errors.Join(err, fmt.Errorf("remove failed enrollment: %w", cleanupErr))
			}
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	if existing.HostID != row.HostID || existing.InstanceID != row.InstanceID || existing.Peer != row.Peer ||
		existing.ProviderRef != row.ProviderRef || existing.Transport != row.Transport || existing.CertSHA256 != row.CertSHA256 {
		return errors.New("persisted guest identity differs from registration")
	}
	return n.service.Register(guest)
}

func (n NativeGuest) EnrollGuest(ctx context.Context, peer string, csrPEM []byte, issuer *guestservice.CertificateIssuer) (guestservice.Guest, enrollment.Response, error) {
	if n.service == nil || n.ledger == nil || issuer == nil {
		return guestservice.Guest{}, enrollment.Response{}, errors.New("native guest enrollment is not configured")
	}
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return guestservice.Guest{}, enrollment.Response{}, errors.New("invalid Guest certificate request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return guestservice.Guest{}, enrollment.Response{}, fmt.Errorf("parse Guest certificate request: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return guestservice.Guest{}, enrollment.Response{}, fmt.Errorf("verify Guest certificate request: %w", err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(csr.PublicKey)
	if err != nil {
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	csrHash := sha256.Sum256(publicKey)
	csrPin := hex.EncodeToString(csrHash[:])

	// Ready bindings are committed to the ledger before they can enroll.
	// Copying another VM's disk may occupy resourcesMu for minutes.
	n.ledger.enrollMu.Lock()
	defer n.ledger.enrollMu.Unlock()
	hostService := &Service{Config: n.config, Ledger: n.ledger}
	bindings, err := hostService.bindings(ctx)
	if err != nil {
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	var bound *Binding
	for i := range bindings {
		if n.config.matchesPeer(bindings[i], peer) {
			copy := bindings[i]
			bound = &copy
			break
		}
	}
	if bound == nil {
		return guestservice.Guest{}, enrollment.Response{}, errors.New("native peer has no active VM resource record")
	}
	providerRef := bound.Key().ProviderRef
	if n.config.VerifyPeer != nil {
		if err := n.config.VerifyPeer(ctx, bound.VMID, peer); err != nil {
			return guestservice.Guest{}, enrollment.Response{}, err
		}
	}
	if n.config.VSOCK == nil {
		peer = bound.VMID
	}
	if providerRef == "" {
		return guestservice.Guest{}, enrollment.Response{}, errors.New("active VM resource record has no provider identity")
	}
	db := n.ledger.db.WithContext(ctx)
	var existing guestEnrollment
	err = db.Where("host_id = ? AND instance_id = ?", n.config.HostID, bound.ID).Take(&existing).Error
	if err == nil {
		if existing.Peer != peer || existing.Transport != string(n.config.guestTransport()) || existing.ProviderRef != string(providerRef) {
			return guestservice.Guest{}, enrollment.Response{}, errors.New("persisted Guest identity differs from native VM identity")
		}
		if !existing.ReinstallPending && (existing.CSRKeySHA256 != csrPin || existing.CertificatePEM == "") {
			return guestservice.Guest{}, enrollment.Response{}, errors.New("Guest identity is already enrolled with a different private key")
		}
		guest := guestservice.Guest{ID: existing.InstanceID, Peer: existing.Peer, ProviderRef: host.ProviderRef(existing.ProviderRef),
			Transport: host.GuestTransport(existing.Transport), CertSHA256: existing.CertSHA256}
		if existing.ReinstallPending || !issuer.Current(existing.CertificatePEM) {
			response, pin, err := issuer.Issue(csrPEM, int64(n.config.HostID), int64(bound.ID), string(providerRef))
			if err != nil {
				return guestservice.Guest{}, enrollment.Response{}, err
			}
			guest.CertSHA256 = pin
			priorPin := existing.CertSHA256
			if err := db.Transaction(func(tx *gorm.DB) error {
				result := tx.Model(&existing).Where("cert_sha256 = ?", existing.CertSHA256).Updates(map[string]any{"cert_sha256": pin, "certificate_pem": string(response.Certificate), "csr_key_sha256": csrPin, "reinstall_pending": false})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return errors.New("Guest enrollment was changed concurrently")
				}
				return n.service.Renew(guest, priorPin)
			}); err != nil {
				return guestservice.Guest{}, enrollment.Response{}, err
			}
			return guest, response, nil
		}
		if err := n.service.Register(guest); err != nil {
			return guestservice.Guest{}, enrollment.Response{}, err
		}
		return guest, issuer.Bundle([]byte(existing.CertificatePEM)), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	response, pin, err := issuer.Issue(csrPEM, int64(n.config.HostID), int64(bound.ID), string(providerRef))
	if err != nil {
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	guest := guestservice.Guest{ID: bound.ID, Peer: peer, ProviderRef: providerRef,
		Transport: n.config.guestTransport(), CertSHA256: pin}
	row := guestEnrollment{HostID: n.config.HostID, InstanceID: guest.ID, Peer: guest.Peer, ProviderRef: string(providerRef),
		Transport: string(guest.Transport), CertSHA256: pin, CSRKeySHA256: csrPin, CertificatePEM: string(response.Certificate)}
	if err := db.Create(&row).Error; err != nil {
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	if err := n.service.Register(guest); err != nil {
		if cleanupErr := db.Delete(&row).Error; cleanupErr != nil {
			return guestservice.Guest{}, enrollment.Response{}, errors.Join(err, fmt.Errorf("remove failed enrollment: %w", cleanupErr))
		}
		return guestservice.Guest{}, enrollment.Response{}, err
	}
	return guest, response, nil
}
