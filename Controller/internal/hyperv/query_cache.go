package hyperv

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type cachedQuery struct {
	value json.RawMessage
	until time.Time
}

type queryCache struct {
	mu      sync.Mutex
	epoch   uint64
	entries map[string]cachedQuery
	flight  singleflight.Group
}

func (c *queryCache) invalidate() {
	c.mu.Lock()
	c.epoch++
	c.entries = nil
	c.mu.Unlock()
}

// Populate slow, read-only inventory independently of the first panel visit.
// Go through Execute so refreshes share the same singleflight and epoch checks.
func (s *Service) WarmPanel(ctx context.Context) {
	tick := time.NewTicker(90 * time.Second)
	defer tick.Stop()
	actions := []string{"network.switches", "network.host", "list", "storage.pools"}
	if s.Config.VSOCK == nil {
		actions = append(actions, "storage.inventory")
	}
	for {
		for _, action := range actions {
			if ctx.Err() != nil {
				return
			}
			read, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, _ = s.Execute(read, Request{Action: action})
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) query(ctx context.Context, b Binding, r Request) (json.RawMessage, error) {
	var params map[string]json.RawMessage
	var force bool
	if len(r.Params) != 0 && json.Unmarshal(r.Params, &params) == nil && params["refresh"] != nil {
		_ = json.Unmarshal(params["refresh"], &force)
		if r.Action != "media.list" {
			delete(params, "refresh")
			r.Params, _ = json.Marshal(params)
		}
	}
	if force {
		if provider, ok := s.Platform.(interface{ Refresh() }); ok {
			provider.Refresh()
		}
	}
	ttl := time.Duration(0)
	switch r.Action {
	case "probe":
		ttl = 4 * time.Second
	case "get", "network.get", "thumbnail":
		ttl = 2 * time.Second
	case "host", "capacity":
		ttl = 5 * time.Second
	case "list", "network.host", "network.switches", "storage.discover":
		ttl = 20 * time.Second
	case "storage.pools", "storage.inventory":
		// Storage inspection walks configured pool paths on the host. Keep its
		// inventory warm long enough that switching between plugin pages does
		// not trigger another disk walk.
		ttl = 2 * time.Minute
	}
	load := func(ctx context.Context) (json.RawMessage, error) {
		value, err := s.run(ctx, b, r)
		if err != nil {
			return nil, err
		}
		return marshal(value), nil
	}
	if ttl == 0 {
		return load(ctx)
	}
	c := &s.queries
	c.mu.Lock()
	epoch := c.epoch
	key := strconv.FormatUint(epoch, 10) + "/" + r.Action + "/" + strconv.FormatInt(int64(b.ID), 10)
	saved, exists := c.entries[key]
	if !force && exists && time.Now().Before(saved.until) {
		c.mu.Unlock()
		return saved.value, nil
	}
	c.mu.Unlock()
	refresh := func(ctx context.Context) (json.RawMessage, error) {
		value, err, _ := c.flight.Do(key, func() (any, error) {
			value, err := load(ctx)
			if err == nil {
				c.mu.Lock()
				if c.epoch == epoch {
					if c.entries == nil {
						c.entries = make(map[string]cachedQuery)
					}
					c.entries[key] = cachedQuery{value, time.Now().Add(ttl)}
				}
				c.mu.Unlock()
			}
			return value, err
		})
		if err != nil {
			return nil, err
		}
		return value.(json.RawMessage), nil
	}
	stale := 2 * time.Minute
	if r.Action == "probe" {
		stale = 12 * time.Second
	}
	if (b.ID == 0 || r.Action == "probe") && !force && exists && time.Now().Before(saved.until.Add(stale)) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.configMu.RLock()
			defer s.configMu.RUnlock()
			_, _ = refresh(ctx)
		}()
		return saved.value, nil
	}
	return refresh(ctx)
}
