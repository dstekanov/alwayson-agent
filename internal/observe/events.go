package observe

import (
	"sync"
	"time"
)

const (
	// MaxEventLog is the number of evidence rows kept for get_events.
	MaxEventLog = 256
	// MaxSeriesMemory is how many evidence UIDs keep their highest series count
	// after the visible row has been evicted. A lower count for a remembered
	// UID stays stale instead of becoming a new row.
	MaxSeriesMemory = 4096
)

// EventRecord is one evidence UID in this workspace and cluster.
// SeriesCount is the highest Event.Series.Count seen. SuppressedCallbacks is
// the dedup ledger's hidden callback count and is not added to SeriesCount.
type EventRecord struct {
	Workspace           string
	Cluster             string
	UID                 string
	ResourceVersion     string
	Namespace           string
	Name                string
	Reason              string
	Message             string
	InvolvedKind        string
	InvolvedNamespace   string
	InvolvedName        string
	SeriesCount         int32
	SuppressedCallbacks int
	Service             string
	Outcome             string
	Memory              string
	FirstSeen           time.Time
	LastSeen            time.Time
}

type seenCount struct {
	count int32
	seq   uint64
}

// EventLog is the bounded get_events buffer. Reads return copies.
type EventLog struct {
	mu        sync.Mutex
	maxLive   int
	maxSeen   int
	seq       uint64
	live      map[string]*EventRecord
	order     []string
	seen      map[string]seenCount
	seenOrder []string
}

// NewEventLog returns an empty buffer. Non-positive limits use the defaults.
func NewEventLog(maxLive int) *EventLog {
	if maxLive <= 0 {
		maxLive = MaxEventLog
	}
	return &EventLog{
		maxLive: maxLive,
		maxSeen: MaxSeriesMemory,
		live:    map[string]*EventRecord{},
		seen:    map[string]seenCount{},
	}
}

// Observe applies one delivery. A lower series count than the highest already
// seen for this UID is stale and changes nothing. An equal count does not
// raise SeriesCount and does not replace ResourceVersion.
func (l *EventLog) Observe(in EventRecord) string {
	if l == nil || in.UID == "" {
		return "skipped"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	key := in.Workspace + "\x00" + in.Cluster + "\x00" + in.UID
	if prev, ok := l.seen[key]; ok && in.SeriesCount < prev.count {
		return "stale"
	}
	cur, exists := l.live[key]
	if exists && in.SeriesCount < cur.SeriesCount {
		return "stale"
	}
	if exists && in.SeriesCount == cur.SeriesCount && in.Outcome == cur.Outcome && in.Memory == cur.Memory && in.Service == cur.Service {
		return "duplicate"
	}
	l.rememberSeen(key, in.SeriesCount)
	if !exists {
		rec := in
		l.live[key] = &rec
		l.order = append(l.order, key)
		l.evictLive()
		return "insert"
	}
	if in.SeriesCount > cur.SeriesCount {
		cur.SeriesCount = in.SeriesCount
		cur.ResourceVersion = in.ResourceVersion
		cur.SuppressedCallbacks = in.SuppressedCallbacks
		cur.LastSeen = in.LastSeen
		cur.Outcome = in.Outcome
		cur.Memory = in.Memory
		cur.Service = in.Service
		cur.Message = in.Message
		cur.Name = in.Name
		return "raise"
	}
	cur.Outcome = in.Outcome
	cur.Memory = in.Memory
	cur.Service = in.Service
	if !in.LastSeen.IsZero() {
		cur.LastSeen = in.LastSeen
	}
	return "refresh"
}

func (l *EventLog) rememberSeen(key string, count int32) {
	l.seq++
	if prev, ok := l.seen[key]; ok {
		if count > prev.count {
			prev.count = count
			prev.seq = l.seq
			l.seen[key] = prev
		}
		return
	}
	l.seen[key] = seenCount{count: count, seq: l.seq}
	l.seenOrder = append(l.seenOrder, key)
	for len(l.seen) > l.maxSeen && len(l.seenOrder) > 0 {
		drop := l.seenOrder[0]
		l.seenOrder = l.seenOrder[1:]
		delete(l.seen, drop)
	}
}

func (l *EventLog) evictLive() {
	for len(l.order) > l.maxLive && len(l.order) > 0 {
		drop := l.order[0]
		l.order = l.order[1:]
		delete(l.live, drop)
	}
}

// List returns a copy of the visible rows.
func (l *EventLog) List() []EventRecord {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]EventRecord, 0, len(l.order))
	for _, key := range l.order {
		rec, ok := l.live[key]
		if !ok {
			continue
		}
		out = append(out, *rec)
	}
	return out
}
