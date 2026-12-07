// Package issue is the in-memory incident store for one process.
//
// An issue stays open for the life of the process. Restarting the process
// starts the sequence again at iss-1. The store is not rebuilt from x-ray.
// Persisted notes carry the process id so a later iss-1 does not refer to
// this process's iss-1.
package issue

import (
	"fmt"
	"sync"
	"time"
)

const (
	// MaxIssues is the number of open incidents kept in this process.
	// A further new key is refused. Nothing is closed to make room.
	MaxIssues = 1024
	// MaxEventRefs is the occurrence history kept on one issue.
	// The first occurrence stays. Older later occurrences are dropped first.
	MaxEventRefs = 32

	// StatusOpen is the status of an issue the agent opened.
	StatusOpen = "open"
	// StatusClosed and StatusMerged are material changes. The model does not
	// set them; Close and Merge are store operations for an explicit caller.
	StatusClosed = "closed"
	StatusMerged = "merged"

	// MemoryStored means the corresponding note was found or written.
	MemoryStored = "stored"
	// MemoryDegraded means a note was not stored. It is not a claim that
	// the write can be repeated, and it is not a claim that the note exists.
	MemoryDegraded = "degraded"
	// MemoryUnwritten means this process has not confirmed a note.
	MemoryUnwritten = "unwritten"

	// DecisionApplied means one model result was accepted for this generation.
	DecisionApplied = "applied"
	// DecisionFallback means the visible severity stayed at the starting rank.
	DecisionFallback = "fallback"
)

// Key is the service-incident identity.
// It is scoped to one workspace and one cluster. The note and the reporting
// controller are not part of it. Those belong to the dedup failure case.
type Key struct {
	Workspace         string
	Cluster           string
	Service           string
	Reason            string
	InvolvedKind      string
	InvolvedNamespace string
	InvolvedName      string
}

func (k Key) String() string {
	return k.Workspace + "|" + k.Cluster + "|" + k.Service + "|" + k.Reason + "|" + k.InvolvedKind + "/" + k.InvolvedNamespace + "/" + k.InvolvedName
}

// EventRef is one occurrence of evidence on an issue.
// Count is Event.Series.Count (or DeprecatedCount). It is not the number of
// suppressed informer callbacks and not the number of occurrences.
// ResourceVersion is the opaque API token captured with that count.
type EventRef struct {
	EventNamespace  string
	EventName       string
	EventUID        string
	ResourceVersion string
	Reason          string
	Note            string
	Count           int32
	At              time.Time
	FactMemory      string
}

// ServiceInfo is the verified catalog record stored with the issue.
// BlastKnown is false when the catalog did not provide a usable radius.
// Blast is then left zero and must not be read as a measured radius.
type ServiceInfo struct {
	Name       string
	QN         string
	Team       string
	Tier       int
	TierKnown  bool
	Blast      float64
	BlastKnown bool
	Downstream []string
	Upstream   []string
}

// Issue is one open incident. ID is the human-readable iss-N for this process.
// Process is the instance scope written into persisted references.
type Issue struct {
	ID               string
	Process          string
	Workspace        string
	Cluster          string
	Key              Key
	StartingSeverity Severity
	Severity         Severity
	Status           string
	Service          ServiceInfo
	Events           []EventRef
	NoteMemory       string
	Memory           string
	// Generation starts at 1. It increases only when a new occurrence is stored.
	// It is the observation revision of this incident, not a new incident.
	// A decision records the revision of the snapshot it scored. A later append
	// does not discard that verdict and does not open another decision.
	Generation uint64
	Decision   Decision
	Created    time.Time
	Updated    time.Time
	// Changed is the last open, close, merge, or severity change.
	// An event append updates Updated and leaves Changed alone.
	Changed time.Time
}

// Ref returns process/id, the persisted identity of this incident.
func (iss Issue) Ref() string {
	if iss.Process == "" || iss.ID == "" {
		return ""
	}
	return iss.Process + "/" + iss.ID
}

// Result is what one OpenOrAppend call did.
type Result struct {
	Issue     Issue
	Created   bool
	Appended  bool
	FirstUID  bool
	Duplicate bool
	Stale     bool
	Full      bool
}

// Store is safe for one writer and concurrent readers.
type Store struct {
	mu        sync.Mutex
	byKey     map[Key]*Issue
	byID      map[string]*Issue
	seq       uint64
	maxIssues int
	maxEvents int
	listeners []ChangeFunc
}

// NewStore returns an empty store with the process limits.
func NewStore() *Store {
	return NewStoreLimits(MaxIssues, MaxEventRefs)
}

// NewStoreLimits returns a store with explicit caps. Non-positive caps use the defaults.
func NewStoreLimits(maxIssues, maxEvents int) *Store {
	if maxIssues <= 0 {
		maxIssues = MaxIssues
	}
	if maxEvents <= 0 {
		maxEvents = MaxEventRefs
	}
	return &Store{
		byKey:     map[Key]*Issue{},
		byID:      map[string]*Issue{},
		maxIssues: maxIssues,
		maxEvents: maxEvents,
	}
}

// OnChange registers a listener for open, close, merge, and severity changes.
// The listener runs without the store lock. An event append does not call it.
func (s *Store) OnChange(fn ChangeFunc) {
	if s == nil || fn == nil {
		return
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, fn)
	s.mu.Unlock()
}

func (s *Store) emit(ev ChangeEvent) {
	if s == nil || ev.Kind == "" {
		return
	}
	s.mu.Lock()
	ls := append([]ChangeFunc(nil), s.listeners...)
	s.mu.Unlock()
	for _, fn := range ls {
		if fn != nil {
			fn(ev)
		}
	}
}

// OpenOrAppend opens an issue or records another occurrence.
// A later call does not change the starting severity.
// The same evidence UID is a new occurrence only when its series count is
// strictly greater than the count already stored for that UID. An equal
// count is a duplicate, including when resourceVersion differs. A lower
// count is stale and does not change the stored count or resourceVersion.
func (s *Store) OpenOrAppend(key Key, process string, svc ServiceInfo, ev EventRef, starting Severity, now time.Time) Result {
	if s == nil {
		return Result{}
	}
	s.mu.Lock()
	if iss, ok := s.byKey[key]; ok {
		res := s.appendLocked(iss, svc, ev, now)
		s.mu.Unlock()
		return res
	}
	if len(s.byID) >= s.maxIssues {
		s.mu.Unlock()
		return Result{Full: true}
	}
	s.seq++
	iss := &Issue{
		ID:               fmt.Sprintf("iss-%d", s.seq),
		Process:          process,
		Workspace:        key.Workspace,
		Cluster:          key.Cluster,
		Key:              key,
		StartingSeverity: starting,
		Severity:         starting,
		Status:           StatusOpen,
		Service:          cloneService(svc),
		Events:           []EventRef{ev},
		Memory:           MemoryUnwritten,
		Generation:       1,
		Created:          now,
		Updated:          now,
		Changed:          now,
	}
	s.byKey[key] = iss
	s.byID[iss.ID] = iss
	out := Result{Issue: cloneIssue(iss), Created: true, Appended: true, FirstUID: true}
	evChange := ChangeEvent{Workspace: key.Workspace, IssueIDs: []string{iss.ID}, Kind: ChangeOpened, Severity: starting}
	s.mu.Unlock()
	s.emit(evChange)
	return out
}

// Close marks an open issue closed and notifies listeners.
// A missing or already closed issue is unchanged.
func (s *Store) Close(id string, now time.Time) (Issue, bool) {
	if s == nil {
		return Issue{}, false
	}
	s.mu.Lock()
	iss, ok := s.byID[id]
	if !ok || iss.Status != StatusOpen {
		s.mu.Unlock()
		return Issue{}, false
	}
	iss.Status = StatusClosed
	iss.Updated = now
	iss.Changed = now
	out := cloneIssue(iss)
	ev := ChangeEvent{Workspace: iss.Workspace, IssueIDs: []string{id}, Kind: ChangeClosed, Severity: iss.Severity}
	s.mu.Unlock()
	s.emit(ev)
	return out, true
}

// Merge marks src merged into dst. Both must be open and distinct.
func (s *Store) Merge(srcID, dstID string, now time.Time) (Issue, Issue, bool) {
	if s == nil || srcID == "" || dstID == "" || srcID == dstID {
		return Issue{}, Issue{}, false
	}
	s.mu.Lock()
	src, okSrc := s.byID[srcID]
	dst, okDst := s.byID[dstID]
	if !okSrc || !okDst || src.Status != StatusOpen || dst.Status != StatusOpen {
		s.mu.Unlock()
		return Issue{}, Issue{}, false
	}
	src.Status = StatusMerged
	src.Updated = now
	src.Changed = now
	dst.Updated = now
	dst.Changed = now
	outSrc, outDst := cloneIssue(src), cloneIssue(dst)
	ev := ChangeEvent{Workspace: src.Workspace, IssueIDs: []string{srcID, dstID}, Kind: ChangeMerged, Severity: dst.Severity}
	s.mu.Unlock()
	s.emit(ev)
	return outSrc, outDst, true
}

func (s *Store) appendLocked(iss *Issue, svc ServiceInfo, ev EventRef, now time.Time) Result {
	max, seen := maxSeries(iss.Events, ev.EventUID)
	if seen && ev.Count < max {
		return Result{Issue: cloneIssue(iss), Stale: true}
	}
	if seen && ev.Count == max {
		return Result{Issue: cloneIssue(iss), Duplicate: true}
	}
	if svc.QN != "" {
		iss.Service = cloneService(svc)
	}
	iss.Events = append(iss.Events, ev)
	s.trimEvents(iss)
	iss.Generation++
	iss.Updated = now
	return Result{
		Issue:    cloneIssue(iss),
		Appended: true,
		FirstUID: !seen,
	}
}

func (s *Store) trimEvents(iss *Issue) {
	for len(iss.Events) > s.maxEvents {
		// Keep the opening occurrence at index 0.
		iss.Events = append(iss.Events[:1], iss.Events[2:]...)
	}
}

func maxSeries(events []EventRef, uid string) (int32, bool) {
	var max int32
	seen := false
	for _, ev := range events {
		if ev.EventUID != uid {
			continue
		}
		if !seen || ev.Count > max {
			max = ev.Count
		}
		seen = true
	}
	return max, seen
}

// RecordMemory stores the fact-note outcome on the occurrence that carries
// this UID and series count. It does not change the count.
func (s *Store) RecordMemory(id, uid string, series int32, fact string) (Issue, bool) {
	if s == nil || (fact != MemoryStored && fact != MemoryDegraded) {
		return Issue{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byID[id]
	if !ok {
		return Issue{}, false
	}
	found := false
	for i := len(iss.Events) - 1; i >= 0; i-- {
		ev := &iss.Events[i]
		if ev.EventUID == uid && ev.Count == series {
			ev.FactMemory = fact
			found = true
			break
		}
	}
	if !found {
		return Issue{}, false
	}
	iss.Memory = aggregateMemory(iss)
	return cloneIssue(iss), true
}

// RecordNote stores the derived-note outcome for the issue.
// An empty value is ignored. A later occurrence does not have to call this.
func (s *Store) RecordNote(id, note string) (Issue, bool) {
	if s == nil || (note != MemoryStored && note != MemoryDegraded) {
		return Issue{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byID[id]
	if !ok {
		return Issue{}, false
	}
	iss.NoteMemory = note
	iss.Memory = aggregateMemory(iss)
	return cloneIssue(iss), true
}

func aggregateMemory(iss *Issue) string {
	if iss.NoteMemory == MemoryDegraded {
		return MemoryDegraded
	}
	anyFact := false
	for _, ev := range iss.Events {
		if ev.FactMemory == MemoryDegraded {
			return MemoryDegraded
		}
		if ev.FactMemory == MemoryStored {
			anyFact = true
		}
	}
	if anyFact && (iss.NoteMemory == MemoryStored || iss.NoteMemory == "") {
		return MemoryStored
	}
	return MemoryUnwritten
}

// Get returns a copy, or false when the id is unknown.
func (s *Store) Get(id string) (Issue, bool) {
	if s == nil {
		return Issue{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byID[id]
	if !ok {
		return Issue{}, false
	}
	return cloneIssue(iss), true
}

// List returns a copy of every issue. Order is not significant.
func (s *Store) List() []Issue {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Issue, 0, len(s.byID))
	for _, iss := range s.byID {
		out = append(out, cloneIssue(iss))
	}
	return out
}

// ApplyStatus is the result of one conditional decision write.
type ApplyStatus int

const (
	// ApplyWritten means this call recorded the decision.
	ApplyWritten ApplyStatus = iota
	// ApplyStale is not returned for an appended occurrence. Observation
	// revision is not the settlement key.
	ApplyStale
	// ApplySettled means a decision was already recorded.
	ApplySettled
	// ApplyMissing means the id is not in this store.
	ApplyMissing
	// ApplyInactive means the issue is closed or merged. The verdict is not written.
	ApplyInactive
)

// ApplyDecision records one decision for an open issue. generation is the
// observation revision of the snapshot that was scored. It is stored as
// provenance and is not compared with the issue's current revision, so an
// append during the call does not drop the verdict. A second call, a missing
// id, and a closed or merged issue do not write. StartingSeverity is unchanged.
// A fallback leaves Severity at the rank already stored.
func (s *Store) ApplyDecision(id string, generation uint64, upd DecisionUpdate, now time.Time) (Issue, ApplyStatus) {
	if s == nil || (upd.State != DecisionApplied && upd.State != DecisionFallback) {
		return Issue{}, ApplyMissing
	}
	s.mu.Lock()
	iss, ok := s.byID[id]
	if !ok {
		s.mu.Unlock()
		return Issue{}, ApplyMissing
	}
	if iss.Status != StatusOpen {
		out := cloneIssue(iss)
		s.mu.Unlock()
		return out, ApplyInactive
	}
	if iss.Decision.State == DecisionApplied || iss.Decision.State == DecisionFallback {
		out := cloneIssue(iss)
		s.mu.Unlock()
		return out, ApplySettled
	}
	prev := iss.Severity
	if upd.State == DecisionApplied {
		iss.Severity = upd.Severity
	}
	iss.Decision = Decision{
		State:       upd.State,
		Generation:  generation,
		Verdict:     upd.Verdict,
		Confidence:  upd.Confidence,
		Probability: upd.Probability,
		Model:       upd.Model,
		Fallback:    upd.Fallback,
		Reason:      upd.Reason,
	}
	if !now.IsZero() {
		iss.Updated = now
	}
	var ev *ChangeEvent
	if iss.Severity != prev {
		if !now.IsZero() {
			iss.Changed = now
		}
		change := ChangeEvent{
			Workspace: iss.Workspace, IssueIDs: []string{id}, Kind: ChangeSeverity,
			Severity: iss.Severity, From: prev, To: iss.Severity,
		}
		ev = &change
	}
	out := cloneIssue(iss)
	s.mu.Unlock()
	if ev != nil {
		s.emit(*ev)
	}
	return out, ApplyWritten
}

func cloneIssue(iss *Issue) Issue {
	c := *iss
	if iss.Events != nil {
		c.Events = append([]EventRef(nil), iss.Events...)
	}
	c.Service = cloneService(iss.Service)
	return c
}

func cloneService(svc ServiceInfo) ServiceInfo {
	svc.Downstream = append([]string(nil), svc.Downstream...)
	svc.Upstream = append([]string(nil), svc.Upstream...)
	return svc
}
