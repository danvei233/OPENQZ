package master

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"
)

type portRangeRead struct {
	done       chan struct{}
	start, end int
	occupied   map[int]bool
	expires    time.Time
	err        error
}

// Publish only complete snapshots. Deleting a pending entry detaches its
// readers: a late reply can never repopulate the cache after a mutation.
func (s *Service) readPortRange(ctx context.Context, id int64, read func(context.Context, int64) (int, int, []int, error)) (*portRangeRead, error) {
	for {
		next := &portRangeRead{done: make(chan struct{})}
		entry, loaded := s.portRanges.LoadOrStore(id, next)
		r := entry.(*portRangeRead)
		if !loaded {
			go func() {
				query, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
				defer cancel()
				defer close(r.done)
				start, end, used, err := read(query, id)
				if err == nil && (start < 1 || end < start || end > 65535) {
					err = fmt.Errorf("%w: 宿主机尚未配置公网端口池", ErrConflict)
				}
				if err != nil {
					r.err = err
					s.portRanges.CompareAndDelete(id, r)
					return
				}
				r.start, r.end = start, end
				r.occupied = make(map[int]bool, len(used))
				for _, port := range used {
					r.occupied[port] = true
				}
				r.expires = s.Now().Add(4 * time.Second)
			}()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.done:
			if r.err != nil {
				return nil, r.err
			}
			if s.Now().Before(r.expires) {
				return r, nil
			}
			s.portRanges.CompareAndDelete(id, r)
		}
	}
}

func (s *Service) invalidatePorts(node Node, instance Instance) {
	if id, _, err := ControllerIDs(node, instance); err == nil && id > 0 {
		s.portRanges.Delete(id)
	}
}

func (s *Service) portNode(ctx context.Context, node Node, instance Instance) (Node, error) {
	id, _, err := ControllerIDs(node, instance)
	if err != nil || id == 0 {
		return node, err
	}
	reader, ok := s.node.(interface {
		ForwardRange(context.Context, int64) (int, int, []int, error)
	})
	if !ok {
		return node, ErrConflict
	}
	r, err := s.readPortRange(ctx, id, reader.ForwardRange)
	if err != nil {
		return node, err
	}
	opts := map[string]any{}
	maps.Copy(opts, node.Options)
	opts["min_port"], opts["max_port"] = r.start, r.end
	node.occupiedPorts = r.occupied
	node.Options = opts
	return node, nil
}

type networkPortRepository interface {
	AvailableNetworkPorts(context.Context, Node, string, []string, int) ([]string, error)
}

func (s *Service) AvailableInstancePorts(ctx context.Context, principal Principal, id, keyword string, limit int) ([]string, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	if err := s.instanceOperationConflict(ctx, instance); err != nil {
		return nil, err
	}
	if instance.State != "running" && instance.State != "stopped" {
		return nil, fmt.Errorf("%w: 实例当前状态为%s，请在运行中或已关机时查询可用端口", ErrConflict, instanceStateName(instance.State))
	}
	keyword = strings.TrimSpace(keyword)
	if len(keyword) > 5 || strings.Trim(keyword, "0123456789") != "" {
		return nil, fmt.Errorf("%w: 端口关键字 keyword 仅支持最多 5 位数字", ErrInvalid)
	}
	if limit < 1 || limit > 20 {
		return nil, fmt.Errorf("%w: 查询数量 limit 范围为 1 到 20", ErrInvalid)
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return nil, err
	}
	node, err = s.portNode(ctx, node, instance)
	if err != nil {
		return nil, err
	}
	return s.availableNetworkPorts(ctx, node, instance.ID, keyword, limit)
}

func (s *Service) availableNetworkPorts(ctx context.Context, node Node, instanceID, keyword string, limit int) ([]string, error) {
	repository, ok := s.repo.(networkPortRepository)
	if !ok {
		return nil, ErrConflict
	}
	min, max := numberOption(node.Options, "min_port"), numberOption(node.Options, "max_port")
	if min == 0 {
		min = 10000
	}
	if max == 0 {
		max = 50000
	}
	if min < 1 || max > 65535 || min > max {
		return nil, fmt.Errorf("%w: 节点端口范围无效", ErrInvalid)
	}
	denied := make(map[string]bool)
	deniedOption, _ := node.Options["no_port"].(string)
	for _, value := range strings.Split(deniedOption, ",") {
		denied[strings.TrimSpace(value)] = true
	}
	result := make([]string, 0, limit)
	candidates := make([]string, 0, 128)
	for port := min; port <= max; port++ {
		value := strconv.Itoa(port)
		if !node.occupiedPorts[port] && !denied[value] && strings.Contains(value, keyword) {
			candidates = append(candidates, value)
		}
		if len(candidates) == cap(candidates) || (port == max && len(candidates) > 0) {
			free, err := repository.AvailableNetworkPorts(ctx, node, instanceID, candidates, limit-len(result))
			if err != nil {
				return nil, err
			}
			result = append(result, free...)
			if len(result) == limit {
				break
			}
			candidates = candidates[:0]
		}
	}
	return result, nil
}
