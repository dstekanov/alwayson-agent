package controller

import (
	"sync"
	"time"
)

// Clock provides the current time. Tests inject a manual clock.
// A nil clock uses the wall clock.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

const (
	recordEvent   = "event"
	recordSummary = "summary"

	// Flush reasons recorded on summary lines.
	flushExpiry   = "expiry"
	flushEviction = "eviction"
	flushDelete   = "delete"
	flushShutdown = "shutdown"

	// Defaults match config.Default. A non-positive option uses these.
	defaultDedupWindow  = 5 * time.Minute
	defaultDedupMaxKeys = 10000
)

// dedupKey is the identity of one repeated condition. Event name and
// Event namespace are not part of it: two Event objects for the same
// condition collapse. A different note, reason, type, involved object,
// or reporting controller does not.
type dedupKey struct {
	typ                 string
	reason              string
	involvedKind        string
	involvedNamespace   string
	involvedName        string
	note                string
	reportingController string
}

func dedupKeyOf(s Summary) dedupKey {
	return dedupKey{
		typ:                 s.Type,
		reason:              s.Reason,
		involvedKind:        s.InvolvedKind,
		involvedNamespace:   s.InvolvedNamespace,
		involvedName:        s.InvolvedName,
		note:                s.Message,
		reportingController: s.ReportingController,
	}
}

type logRecord struct {
	kind      string
	summary   Summary
	repeats   int
	firstSeen time.Time
	lastSeen  time.Time
	flush     string
}

// dedupEntry is one open fixed window. suppressed counts informer
// callbacks hidden after the first logged line. It is not Series.Count.
type dedupEntry struct {
	firstSeen  time.Time
	lastSeen   time.Time
	suppressed int
	last       Summary
}

// deduper is an in-memory fixed-window ledger. The window is anchored
// at firstSeen and does not move when a repeat arrives.
type deduper struct {
	mu      sync.Mutex
	clock   Clock
	window  time.Duration
	maxKeys int
	sealed  bool
	entries map[dedupKey]*dedupEntry
}

func newDeduper(clock Clock, window time.Duration, maxKeys int) *deduper {
	if clock == nil {
		clock = realClock{}
	}
	if window <= 0 {
		window = defaultDedupWindow
	}
	if maxKeys <= 0 {
		maxKeys = defaultDedupMaxKeys
	}
	return &deduper{
		clock:   clock,
		window:  window,
		maxKeys: maxKeys,
		entries: make(map[dedupKey]*dedupEntry),
	}
}

func summaryRecord(e *dedupEntry, flush string) logRecord {
	return logRecord{
		kind:      recordSummary,
		summary:   e.last,
		repeats:   e.suppressed,
		firstSeen: e.firstSeen,
		lastSeen:  e.lastSeen,
		flush:     flush,
	}
}

// observe records an add or update. A repeat inside the window returns
// nothing. An arrival at or after firstSeen+window emits an expiry
// summary when callbacks were suppressed, then opens a new window.
// After flush seals the ledger, the event is returned for logging and
// is not stored.
func (d *deduper) observe(s Summary) []logRecord {
	now := d.clock.Now()
	k := dedupKeyOf(s)

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sealed {
		return []logRecord{{kind: recordEvent, summary: s}}
	}

	e, ok := d.entries[k]
	if ok && now.Sub(e.firstSeen) < d.window {
		e.lastSeen = now
		e.suppressed++
		e.last = s
		return nil
	}

	var out []logRecord
	if ok && e.suppressed > 0 {
		out = append(out, summaryRecord(e, flushExpiry))
	}
	if ok {
		delete(d.entries, k)
	}
	out = append(out, d.evictToCapLocked(now)...)
	d.entries[k] = &dedupEntry{firstSeen: now, lastSeen: now, last: s}
	out = append(out, logRecord{kind: recordEvent, summary: s})
	return out
}

// flushKey emits a delete summary for a key that has suppressed repeats,
// then forgets the key. The delete line itself is logged by the caller.
func (d *deduper) flushKey(s Summary) []logRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sealed {
		return nil
	}
	k := dedupKeyOf(s)
	e, ok := d.entries[k]
	if !ok {
		return nil
	}
	delete(d.entries, k)
	if e.suppressed == 0 {
		return nil
	}
	return []logRecord{summaryRecord(e, flushDelete)}
}

// sweep emits expiry summaries for windows that have reached firstSeen+window.
func (d *deduper) sweep() []logRecord {
	now := d.clock.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sealed {
		return nil
	}
	return d.sweepLocked(now)
}

// flush seals the ledger, emits one shutdown summary per key that still
// has suppressed repeats, and drops every key. A second flush is empty.
func (d *deduper) flush() []logRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sealed = true
	var out []logRecord
	for k, e := range d.entries {
		if e.suppressed > 0 {
			out = append(out, summaryRecord(e, flushShutdown))
		}
		delete(d.entries, k)
	}
	return out
}

func (d *deduper) sweepLocked(now time.Time) []logRecord {
	var out []logRecord
	for k, e := range d.entries {
		if now.Sub(e.firstSeen) < d.window {
			continue
		}
		if e.suppressed > 0 {
			out = append(out, summaryRecord(e, flushExpiry))
		}
		delete(d.entries, k)
	}
	return out
}

// evictToCapLocked drops expired keys, then removes the least recently
// updated key until there is room for one insert. Caller holds d.mu.
func (d *deduper) evictToCapLocked(now time.Time) []logRecord {
	out := d.sweepLocked(now)
	for len(d.entries) >= d.maxKeys {
		var (
			oldest     dedupKey
			oldestTime time.Time
			found      bool
		)
		for k, e := range d.entries {
			if !found || e.lastSeen.Before(oldestTime) {
				oldest, oldestTime, found = k, e.lastSeen, true
			}
		}
		if !found {
			break
		}
		e := d.entries[oldest]
		if e.suppressed > 0 {
			out = append(out, summaryRecord(e, flushEviction))
		}
		delete(d.entries, oldest)
	}
	return out
}

func (d *deduper) len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.entries)
}
