package catalog

import (
	"sync"
	"time"
)

// Store is the process catalog. A snapshot that has not been loaded does
// not hide the process service cache. Replace marks the snapshot loaded.
type Store struct {
	mu   sync.Mutex
	snap Snapshot
}

// NewStore returns an unloaded store.
func NewStore() *Store {
	return &Store{}
}

// Snapshot returns a copy of the current load.
func (s *Store) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return copySnap(s.snap)
}

// Replace stores a loaded snapshot. Loaded is set even when Nodes is empty,
// so an empty catalog is distinct from a store that has not been read.
func (s *Store) Replace(snap Snapshot) {
	if s == nil {
		return
	}
	snap.Loaded = true
	if snap.LoadedAt.IsZero() {
		snap.LoadedAt = time.Now().UTC()
	}
	s.mu.Lock()
	s.snap = copySnap(snap)
	s.mu.Unlock()
}

// MarkStale keeps a loaded snapshot and records why the latest refresh failed.
// An unloaded store stays unloaded so the process service cache remains visible.
func (s *Store) MarkStale(note string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.snap.Loaded {
		return
	}
	s.snap.Stale = true
	if note != "" {
		s.snap.Note = note
	}
}

// Walk validates the request against the loaded snapshot.
// An unloaded store reports that the catalog is missing.
func (s *Store) Walk(name, qn, direction string, depth int) (Walk, error) {
	if s == nil {
		return Walk{}, errNotConfigured
	}
	snap := s.Snapshot()
	if !snap.Loaded {
		if _, err := ParseDirection(direction); err != nil {
			return Walk{}, err
		}
		if depth != 0 && (depth < 1 || depth > 3) {
			return Walk{}, errDepth
		}
		if name == "" && qn == "" {
			return Walk{}, errName
		}
		return Walk{
			Service: name, QN: qn, Upstream: []Hop{}, Downstream: []Hop{},
			Note: "catalog is missing",
		}, nil
	}
	return New(snap).Walk(name, qn, direction, depth)
}

func copySnap(snap Snapshot) Snapshot {
	snap.Nodes = append([]Node(nil), snap.Nodes...)
	for i := range snap.Nodes {
		snap.Nodes[i].Calls = append([]string(nil), snap.Nodes[i].Calls...)
		snap.Nodes[i].CalledBy = append([]string(nil), snap.Nodes[i].CalledBy...)
	}
	return snap
}
