package master

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"openqz/domain"
)

// ControllerIDs resolves an explicit binding. Instance-level bindings let a
// host run both controllers while each VM uses its selected management path.
func ControllerIDs(node Node, instance Instance) (hostID, instanceID int64, err error) {
	if instance.ControllerHostID > 0 && instance.ControllerInstanceID > 0 {
		return instance.ControllerHostID, instance.ControllerInstanceID, nil
	}
	value, configured := instance.Configuration["controllerHostId"]
	if !configured {
		value, configured = node.Options["controllerHostId"]
	}
	if !configured {
		return 0, 0, nil
	}
	parse := func(value any) (int64, error) {
		id, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
		if err != nil || id <= 0 {
			return 0, domain.ErrControllerID
		}
		return id, nil
	}
	hostID, err = parse(value)
	if err != nil {
		return 0, 0, err
	}
	value, configured = instance.Configuration["controllerInstanceId"]
	if !configured {
		value = instance.ID
	}
	instanceID, err = parse(value)
	return hostID, instanceID, err
}

type controllerIdentityClient interface {
	ControllerIdentity(context.Context, int64, int64) (string, string, error)
}

type controllerBindingRepository interface {
	BindInstanceController(context.Context, Instance, int64, int64, string) error
}

// BindInstanceController verifies the enrolled native identity before selecting
// the management path. It leaves the legacy node and its connection intact.
func (s *Service) BindInstanceController(ctx context.Context, id string, hostID, instanceID int64) (Instance, error) {
	if hostID <= 0 || instanceID <= 0 {
		return Instance{}, ErrInvalid
	}
	instance, err := s.repo.Instance(ctx, id)
	if err != nil {
		return Instance{}, err
	}
	if instance.BusyTask != "" && instance.BusyTask != "0" {
		return Instance{}, ErrConflict
	}
	client, ok := s.node.(controllerIdentityClient)
	if !ok {
		return Instance{}, ErrConflict
	}
	name, vmID, err := client.ControllerIdentity(ctx, hostID, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if name != instance.Name || vmID == "" {
		return Instance{}, fmt.Errorf("%w: 宿主机虚拟机名称与当前实例不匹配", ErrConflict)
	}
	if instance.ControllerVMID != "" && instance.ControllerVMID != vmID {
		return Instance{}, fmt.Errorf("%w: 虚拟机原生标识发生变化", ErrConflict)
	}
	repository, ok := s.repo.(controllerBindingRepository)
	if !ok {
		return Instance{}, ErrConflict
	}
	if err := repository.BindInstanceController(ctx, instance, hostID, instanceID, vmID); err != nil {
		return Instance{}, err
	}
	return s.repo.Instance(ctx, instance.ID)
}

type GuestServiceStatus struct {
	State       string          `json:"state"`
	ReasonCode  string          `json:"reasonCode,omitempty"`
	Generation  uint64          `json:"generation"`
	LastSeenAt  *time.Time      `json:"lastSeenAt,omitempty"`
	ObservedAt  time.Time       `json:"observedAt"`
	Environment json.RawMessage `json:"environment,omitempty"`
}

type guestStatusClient interface {
	GuestStatus(context.Context, Node, Instance) (GuestServiceStatus, error)
}

func (s *Service) GuestStatus(ctx context.Context, principal Principal, id string) (GuestServiceStatus, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return GuestServiceStatus{}, err
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return GuestServiceStatus{}, err
	}
	if client, ok := s.node.(guestStatusClient); ok {
		return client.GuestStatus(ctx, node, instance)
	}
	return GuestServiceStatus{State: "not_configured", ReasonCode: "legacy_controller", ObservedAt: s.Now().UTC()}, nil
}

// ManagedTemplate keeps the disk format tied to the node platform.
func ManagedTemplate(platform, name string) bool {
	suffix := map[string]string{"hyperv": "-guest.vhdx", "kvm": "-guest.qcow2"}[platform]
	return suffix != "" && len(name) > len(suffix) && validImage.MatchString(name) && strings.HasSuffix(strings.ToLower(name), suffix)
}
