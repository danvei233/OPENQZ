package hypervpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

type taskSample struct {
	rows []json.RawMessage
	at   time.Time
	id   string
}
type taskInventory struct {
	views sync.Map
}
type taskView struct {
	mu     sync.Mutex
	last   *taskSample
	pages  map[string]*taskSample
	serial uint64
}

func (p *plugin) readTasks(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var q struct {
		View, Snapshot string
		Offset         int
		Refresh        bool
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	switch q.View {
	case "processes", "performance", "services", "startup", "connections", "hardware":
	default:
		return nil, errors.New("未知任务管理器视图")
	}
	if q.Offset < 0 || (q.Offset > 0 && q.Snapshot == "") {
		return nil, errors.New("分页参数无效")
	}
	entry, _ := p.inventory.views.LoadOrStore(q.View, &taskView{})
	s := entry.(*taskView)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pages == nil {
		s.pages = map[string]*taskSample{}
	}
	for k, v := range s.pages {
		if time.Since(v.at) > time.Minute {
			delete(s.pages, k)
		}
	}
	v := s.last
	ttl := 3 * time.Second
	switch q.View {
	case "startup", "hardware", "services":
		ttl = 30 * time.Second
	}
	if q.Snapshot != "" {
		v = s.pages[q.View+"/"+q.Snapshot]
		if v == nil {
			return nil, errors.New("数据已更新，请刷新")
		}
	} else if v == nil || time.Since(v.at) >= ttl || (q.Refresh && time.Since(v.at) > time.Second) {
		data, err := p.service.Platform.Execute(ctx, "host.task.data", map[string]string{"view": q.View})
		if err != nil {
			return nil, err
		}
		var payload struct {
			Rows []json.RawMessage `json:"rows"`
		}
		if err = json.Unmarshal(data, &payload); err != nil {
			return nil, err
		}
		s.serial++
		v = &taskSample{payload.Rows, time.Now().UTC(), fmt.Sprint(s.serial)}
		s.last = v
		s.pages[q.View+"/"+v.id] = v
	}
	if q.Offset > len(v.rows) {
		return nil, errors.New("页码超出范围")
	}
	end, n := q.Offset, 0
	for end < len(v.rows) && n+len(v.rows[end])+1 < 48<<10 {
		n += len(v.rows[end]) + 1
		end++
	}
	if end == q.Offset && end < len(v.rows) {
		return nil, errors.New("单条记录过大")
	}
	return json.Marshal(map[string]any{"rows": v.rows[q.Offset:end], "total": len(v.rows), "next": end, "snapshot": v.id, "at": v.at})
}
