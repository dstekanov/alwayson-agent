// Package predict is a deterministic recurrence baseline.
//
// It counts repeated warning reasons for one service inside a window.
// The likelihood is unknown. The count is an observation, not a calibrated
// probability and not a lead time. A prediction never opens an incident.
package predict

import (
	"sync"
	"time"
)

const (
	BasisObserved      = "observed_recurrence"
	LikelihoodUnknown  = "unknown"
	StatusActive       = "active"
	StatusInsufficient = "insufficient"
	StatusExpired      = "expired"
)

// Record is one explainable prediction. Likelihood is never a probability.
type Record struct {
	ID          string
	Workspace   string
	Cluster     string
	Service     string
	Reason      string
	Observed    int
	Basis       string
	Likelihood  string
	Horizon     string
	Status      string
	Window      time.Duration
	Expires     time.Time
	Evidence    []string
	ConfirmedBy string
}

// Baseline counts synthetic or live events in memory.
type Baseline struct {
	mu      sync.Mutex
	window  time.Duration
	need    int
	horizon time.Duration
	seen    map[string][]sample
}

type sample struct {
	at  time.Time
	uid string
}

// NewBaseline returns a counter. window is how far back events count.
// need is the minimum distinct evidence ids. horizon is how long a fired
// record stays active after the latest event.
func NewBaseline(window time.Duration, need int, horizon time.Duration) *Baseline {
	if window <= 0 {
		window = time.Hour
	}
	if need < 2 {
		need = 3
	}
	if horizon <= 0 {
		horizon = window
	}
	return &Baseline{window: window, need: need, horizon: horizon, seen: map[string][]sample{}}
}

// Observe records one warning. An empty service is ignored.
func (b *Baseline) Observe(workspace, cluster, service, reason, uid string, at time.Time) {
	if b == nil || service == "" || reason == "" || workspace == "" || uid == "" {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	key := workspace + "\x00" + cluster + "\x00" + service + "\x00" + reason
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := b.seen[key]
	for _, row := range rows {
		if row.uid == uid {
			return
		}
	}
	rows = append(rows, sample{at: at, uid: uid})
	cut := at.Add(-b.window)
	kept := rows[:0]
	for _, row := range rows {
		if !row.at.Before(cut) {
			kept = append(kept, row)
		}
	}
	b.seen[key] = kept
}

// List returns records for one workspace and cluster.
// Below the threshold the status is insufficient and the row is still returned
// so a caller can tell a missing pattern from an expired one.
func (b *Baseline) List(workspace, cluster string, now time.Time) []Record {
	if b == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Record
	for key, rows := range b.seen {
		parts := splitKey(key)
		if len(parts) != 4 || parts[0] != workspace || parts[1] != cluster {
			continue
		}
		fresh := make([]sample, 0, len(rows))
		for _, row := range rows {
			if !row.at.Before(now.Add(-b.window)) {
				fresh = append(fresh, row)
			}
		}
		b.seen[key] = fresh
		if len(fresh) == 0 {
			continue
		}
		latest := fresh[0].at
		ids := make([]string, 0, len(fresh))
		for _, row := range fresh {
			ids = append(ids, row.uid)
			if row.at.After(latest) {
				latest = row.at
			}
		}
		status := StatusInsufficient
		expires := latest.Add(b.horizon)
		if len(fresh) >= b.need {
			status = StatusActive
			if now.After(expires) {
				status = StatusExpired
			}
		}
		out = append(out, Record{
			ID: parts[2] + "/" + parts[3], Workspace: parts[0], Cluster: parts[1],
			Service: parts[2], Reason: parts[3], Observed: len(fresh),
			Basis: BasisObserved, Likelihood: LikelihoodUnknown, Horizon: b.horizon.String(),
			Status: status, Window: b.window, Expires: expires, Evidence: ids,
		})
	}
	return out
}

func splitKey(key string) []string {
	out := make([]string, 0, 4)
	start := 0
	for i := 0; i <= len(key); i++ {
		if i == len(key) || key[i] == 0 {
			out = append(out, key[start:i])
			start = i + 1
		}
	}
	return out
}
