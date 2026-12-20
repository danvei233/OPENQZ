package hyperv

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

type webForward struct {
	HostID        host.ID `json:"-" gorm:"primaryKey;autoIncrement:false"`
	InstanceID    host.ID `json:"instanceId"`
	ID            host.ID `json:"id" gorm:"primaryKey;autoIncrement:false"`
	Name          string  `json:"name"`
	Domain        string  `json:"domain,omitempty"`
	GuestPort     uint16  `json:"guestPort"`
	HostPort      uint16  `json:"hostPort"`
	HTTPSHostPort uint16  `json:"httpsHostPort,omitempty" gorm:"column:https_host_port"`
	LastError     string  `json:"lastError"`
}

func (webForward) TableName() string { return "hyperv_web_forwards" }

func (s *Service) web(ctx context.Context, b Binding, r Request) (any, error) {
	if r.Action == "web.list" {
		rows := []webForward{}
		err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, b.ID).Order("id").Find(&rows).Error
		return rows, err
	}
	if s.Rescue == nil {
		return nil, errors.New("请先接入 GuestService 原生转发")
	}
	input, err := params[struct {
		ID            host.ID `json:"id"`
		Name          string  `json:"name"`
		Domain        string  `json:"domain"`
		GuestPort     uint16  `json:"guestPort"`
		HostPort      uint16  `json:"hostPort"`
		HTTPSHostPort uint16  `json:"httpsHostPort"`
	}](r.Params)
	if err != nil {
		return nil, err
	}
	db := s.Ledger.db.WithContext(ctx)
	var old webForward
	if r.Action == "web.delete" || r.Action == "web.update" {
		if err := db.Where("host_id=? AND instance_id=? AND id=?", s.Config.HostID, b.ID, input.ID).Take(&old).Error; err != nil {
			return nil, err
		}
	}
	if r.Action == "web.delete" {
		if err := s.stopWeb(old); err != nil {
			return nil, err
		}
		return true, db.Delete(&old).Error
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Domain != "" {
		input.Domain = webDomain(input.Domain)
		if input.Domain == "" {
			return nil, domain.ErrWebDomain
		}
		if input.Name == "" {
			input.Name = input.Domain
		}
		if input.HostPort == 0 {
			input.HostPort = 80
		}
		if input.HTTPSHostPort == 0 {
			input.HTTPSHostPort = 443
		}
		input.GuestPort = 80
	}
	if input.HTTPSHostPort != 0 && (input.GuestPort != 80 || input.HTTPSHostPort == input.HostPort) {
		return nil, domain.ErrWebPorts
	}
	if input.ID <= 0 || input.GuestPort == 0 || input.HostPort == 0 || input.Name == "" || len(input.Name) > 253 {
		return nil, errors.New("请填写名称、来宾端口和母机端口")
	}
	if !s.guestOnline(ctx, b) {
		return nil, domain.ErrWebOffline
	}
	row := webForward{HostID: s.Config.HostID, InstanceID: b.ID, ID: input.ID, Name: input.Name, Domain: input.Domain, GuestPort: input.GuestPort, HostPort: input.HostPort, HTTPSHostPort: input.HTTPSHostPort}
	ports := []uint16{row.HostPort}
	if row.HTTPSHostPort != 0 {
		ports = append(ports, row.HTTPSHostPort)
	}
	for _, port := range ports {
		if s.Config.VsockPortStart != 0 && port >= s.Config.VsockPortStart && port <= s.Config.VsockPortEnd {
			return nil, errors.New("请选择灾备 vsock 池以外的母机端口")
		}
	}
	// Reserve both ports together, but do not hold the host lock during a guest handshake.
	if err := func() error {
		s.Ledger.resourcesMu.Lock()
		defer s.Ledger.resourcesMu.Unlock()
		var occupied []webForward
		if err := db.Where("host_id=? AND (host_port IN ? OR https_host_port IN ?)", s.Config.HostID, ports, ports).Find(&occupied).Error; err != nil {
			return err
		}
		for _, other := range s.Ledger.webEdits {
			occupied = append(occupied, other)
		}
		for _, other := range occupied {
			if other.ID != old.ID && row.conflicts(other) {
				return domain.ErrWebOccupied
			}
		}
		if old.ID != 0 {
			if s.Ledger.webEdits == nil {
				s.Ledger.webEdits = make(map[host.ID]webForward)
			}
			s.Ledger.webEdits[row.ID] = row
			return nil
		}
		return db.Create(&row).Error
	}(); err != nil {
		return nil, err
	}
	if old.ID != 0 {
		defer func() {
			s.Ledger.resourcesMu.Lock()
			delete(s.Ledger.webEdits, row.ID)
			s.Ledger.resourcesMu.Unlock()
		}()
		return s.updateWeb(ctx, b, old, row)
	}
	if err := s.startWeb(ctx, b, row); err != nil {
		if stopErr := s.stopWeb(row); stopErr != nil {
			return nil, errors.Join(err, stopErr)
		}
		return nil, errors.Join(err, db.WithContext(context.WithoutCancel(ctx)).Delete(&row).Error)
	}
	return row, nil
}

func (row webForward) conflicts(other webForward) bool {
	if row.HostPort == other.HTTPSHostPort || row.HTTPSHostPort == other.HostPort {
		return true
	}
	shared := row.HostPort == other.HostPort || row.HTTPSHostPort != 0 && row.HTTPSHostPort == other.HTTPSHostPort
	return shared && (row.Domain == "" || other.Domain == "" || row.Domain == other.Domain)
}

func (s *Service) updateWeb(ctx context.Context, b Binding, old, row webForward) (webForward, error) {
	db := s.Ledger.db.WithContext(ctx).Model(&webForward{}).Where("host_id=? AND instance_id=? AND id=?", old.HostID, old.InstanceID, old.ID)
	if old.Domain == row.Domain && old.GuestPort == row.GuestPort && old.HostPort == row.HostPort && old.HTTPSHostPort == row.HTTPSHostPort {
		row.LastError = old.LastError
		return row, db.Update("name", row.Name).Error
	}
	// Raw listeners need an exclusive socket. Named sites can reuse the
	// existing gateway (including an unchanged half of the port pair).
	stopFirst := old.conflicts(row) && (old.Domain == "" || row.Domain == "" || old.HostPort == row.HTTPSHostPort || old.HTTPSHostPort == row.HostPort)
	restore := func(err error) (webForward, error) {
		life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		return webForward{}, errors.Join(err, s.startWeb(life, b, old))
	}
	if stopFirst {
		if err := s.stopWeb(old); err != nil {
			return restore(err)
		}
	}
	if err := s.startWeb(ctx, b, row); err != nil {
		err = errors.Join(err, s.stopWebExcept(row, old))
		if stopFirst {
			return restore(err)
		}
		return webForward{}, err
	}
	if !stopFirst {
		if err := s.stopWebExcept(old, row); err != nil {
			return restore(errors.Join(err, s.stopWebExcept(row, old)))
		}
	}
	if err := db.Select("Name", "Domain", "GuestPort", "HostPort", "HTTPSHostPort", "LastError").Updates(&row).Error; err != nil {
		return restore(errors.Join(err, s.stopWebExcept(row, old)))
	}
	return row, nil
}

func (s *Service) startWeb(ctx context.Context, b Binding, row webForward) error {
	if row.Domain != "" {
		n, ok := s.Rescue.(*NativeRescue)
		if !ok {
			return domain.ErrWebOffline
		}
		return n.startWebsite(ctx, b, row)
	}
	if _, err := s.Rescue.Start(ctx, b, row.GuestPort, row.HostPort); err != nil {
		return fmt.Errorf("TCP %d → %d: %w", row.HostPort, row.GuestPort, err)
	}
	if row.HTTPSHostPort != 0 {
		if _, err := s.Rescue.Start(ctx, b, 443, row.HTTPSHostPort); err != nil {
			return fmt.Errorf("HTTPS %d → 443: %w", row.HTTPSHostPort, err)
		}
	}
	return nil
}
func (s *Service) stopWeb(row webForward) error {
	return s.stopWebExcept(row, webForward{})
}

func (s *Service) stopWebExcept(row, keep webForward) error {
	if row.Domain != "" {
		n, ok := s.Rescue.(*NativeRescue)
		if !ok {
			return domain.ErrWebOffline
		}
		return n.stopWebsite(row, keep)
	}
	err := s.stopRescue(row.InstanceID, row.GuestPort, row.HostPort)
	if row.HTTPSHostPort != 0 {
		err = errors.Join(err, s.stopRescue(row.InstanceID, 443, row.HTTPSHostPort))
	}
	return err
}

func (s *Service) reconcileWeb(ctx context.Context, b Binding) error {
	if s.Rescue == nil || !s.guestOnline(ctx, b) {
		return nil
	}
	var rows []webForward
	if err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, b.ID).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		runErr := s.startWeb(ctx, b, row)
		previous := row.LastError
		row.LastError = ""
		if runErr != nil {
			row.LastError = fmt.Sprintf("转发连接重试中 · %v", runErr)
		}
		if previous == row.LastError {
			continue
		}
		if err := s.Ledger.db.WithContext(ctx).Model(&row).Update("last_error", row.LastError).Error; err != nil {
			return err
		}
	}
	return nil
}
