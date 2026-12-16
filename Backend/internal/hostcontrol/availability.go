package hostcontrol

import (
	"context"
	"time"
)

// Hour buckets retain coverage separately from availability: master outages
// and the period before pairing never count as controller downtime.
type Hour struct {
	HostID                int64 `gorm:"primaryKey;autoIncrement:false"`
	Stamp                 int64 `gorm:"primaryKey;autoIncrement:false;index"`
	Checks, Up, Incidents int
	Last, Since, LastSeen int64
	Online                bool
}

func (Hour) TableName() string { return "controller_heartbeats" }

type ProbeStore interface {
	RecordHours(context.Context, []Hour, int64) error
	Hours(context.Context, int64, int64) ([]Hour, error)
}
type Period struct {
	Days      int `json:"days"`
	Checks    int `json:"checks"`
	Up        int `json:"up"`
	Incidents int `json:"incidents"`
}
type Availability struct {
	Since    int64    `json:"since"`
	Last     int64    `json:"last"`
	LastSeen int64    `json:"lastSeen"`
	Online   bool     `json:"online"`
	Hours    []Period `json:"hours"`
	Stats    []Period `json:"stats"`
}

func (h *Hub) Probe(ctx context.Context, report func(error)) {
	store, ok := h.tasks.(ProbeStore)
	if !ok {
		return
	}
	previous := map[int64]Hour{}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		hosts, err := h.service.Hosts(ctx)
		if err != nil {
			report(err)
			continue
		}
		now := h.service.now().Unix()
		stamp := now - now%3600
		rows := make([]Hour, 0, len(hosts))
		for _, v := range hosts {
			r, known := previous[v.ID]
			if !known {
				history, e := store.Hours(ctx, v.ID, stamp-3600)
				if e != nil {
					report(e)
					continue
				}
				if len(history) > 0 {
					r = history[len(history)-1]
				}
			}
			online := h.Online(v.ID)
			if r.Stamp != stamp {
				r = Hour{HostID: v.ID, Stamp: stamp, Last: r.Last, Since: r.Since, Online: r.Online, LastSeen: r.LastSeen}
			}
			contiguous := r.Last > 0 && now-r.Last <= 45 && now > r.Last
			if !contiguous || r.Online != online {
				r.Since = now
				if contiguous && !online {
					r.Incidents++
				}
			}
			r.Last = now
			r.Online = online
			r.Checks++
			if online {
				r.Up++
				r.LastSeen = now
			}
			rows = append(rows, r)
		}
		if err = store.RecordHours(ctx, rows, stamp-365*86400); err != nil {
			report(err)
			continue
		}
		for _, r := range rows {
			previous[r.HostID] = r
		}
	}
}
func (h *Hub) Availability(ctx context.Context, id int64) (Availability, error) {
	if _, e := h.service.repo.ActiveHost(ctx, id); e != nil {
		return Availability{}, e
	}
	store, ok := h.tasks.(ProbeStore)
	if !ok {
		return Availability{}, ErrMissing
	}
	now := h.service.now().Unix()
	stamp := now - now%3600
	rows, e := store.Hours(ctx, id, stamp-365*86400)
	if e != nil {
		return Availability{}, e
	}
	return summarize(rows, stamp), nil
}
func summarize(rows []Hour, stamp int64) Availability {
	a := Availability{Hours: make([]Period, 24), Stats: []Period{{Days: 1}, {Days: 7}, {Days: 30}, {Days: 365}}}
	for _, r := range rows {
		age := stamp - r.Stamp
		if age < 0 {
			continue
		}
		a.Since, a.Last, a.Online, a.LastSeen = r.Since, r.Last, r.Online, r.LastSeen
		if age < 86400 {
			a.Hours[23-age/3600] = Period{Checks: r.Checks, Up: r.Up, Incidents: r.Incidents}
		}
		for i := range a.Stats {
			p := &a.Stats[i]
			if age < int64(p.Days)*86400 {
				p.Checks += r.Checks
				p.Up += r.Up
				p.Incidents += r.Incidents
			}
		}
	}
	return a
}
