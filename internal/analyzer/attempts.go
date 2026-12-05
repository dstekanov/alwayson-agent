package analyzer

import "sync"

const defaultAttemptLimit = 4096

type reserveResult int

const (
	reserveStored reserveResult = iota
	reserveFailed
	reserveReady
	reserveFull
)

// attemptLedger bounds the evidence and issue-note writes this process has tried.
// A failed or uncertain write stays until the process exits, so it is not retried.
// A stored entry can be evicted. The next delivery then checks the session map
// with an exact attribute match before it writes.
type attemptLedger struct {
	mu    sync.Mutex
	max   int
	seq   uint64
	items map[string]attemptEntry
}

type attemptEntry struct {
	stored bool
	seq    uint64
}

func newAttemptLedger(max int) *attemptLedger {
	if max <= 0 {
		max = defaultAttemptLimit
	}
	return &attemptLedger{max: max, items: map[string]attemptEntry{}}
}

func (l *attemptLedger) reserve(key string) reserveResult {
	if l == nil {
		return reserveFull
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.items[key]; ok {
		if e.stored {
			return reserveStored
		}
		return reserveFailed
	}
	if len(l.items) >= l.max && !l.evictStoredLocked() {
		return reserveFull
	}
	l.seq++
	l.items[key] = attemptEntry{seq: l.seq}
	return reserveReady
}

func (l *attemptLedger) succeed(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.items[key]; ok {
		e.stored = true
		l.items[key] = e
		return
	}
	if len(l.items) >= l.max && !l.evictStoredLocked() {
		return
	}
	l.seq++
	l.items[key] = attemptEntry{stored: true, seq: l.seq}
}

func (l *attemptLedger) forget(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.items, key)
	l.mu.Unlock()
}

func (l *attemptLedger) evictStoredLocked() bool {
	oldest := ""
	var oldestSeq uint64
	found := false
	for key, e := range l.items {
		if !e.stored {
			continue
		}
		if !found || e.seq < oldestSeq {
			oldest, oldestSeq, found = key, e.seq, true
		}
	}
	if !found {
		return false
	}
	delete(l.items, oldest)
	return true
}
