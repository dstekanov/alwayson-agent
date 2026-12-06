package reflection

import (
	"crypto/sha256"
	"encoding/hex"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
)

// PressureReasons are Warning reasons that count as resource pressure.
var PressureReasons = map[string]bool{
	"OOMKilling":               true,
	"OOMKilled":                true,
	"SystemOOM":                true,
	"Evicted":                  true,
	"EvictionThresholdMet":     true,
	"Preempted":                true,
	"FailedScheduling":         true,
	"NodeHasDiskPressure":      true,
	"NodeHasMemoryPressure":    true,
	"NodeHasPIDPressure":       true,
	"FreeDiskSpaceFailed":      true,
	"ImageGCFailed":            true,
	"InsufficientResources":    true,
	"NodeNotReady":             true,
	"KubeletHasDiskPressure":   true,
	"KubeletHasMemoryPressure": true,
}

// Schedule is the clock for one workspace.
type Schedule struct {
	Interval       time.Duration
	MinEarlyGap    time.Duration
	StaleAfter     time.Duration
	CriticalBypass bool
}

// Decision is the scheduler's answer. Wait > 0 means the change stays
// pending until the next check. It is not dropped.
type Decision struct {
	Run     bool
	Trigger string
	Wait    time.Duration
	Bypass  bool
}

// Snapshot is the cheap state a check compares.
type Snapshot struct {
	Workspace   string
	OpenIssues  []issue.Issue
	Pressure    []string
	Fingerprint string
}

type wsState struct {
	lastAttempt time.Time
	lastEarly   time.Time
	lastFP      string
	summaryAt   time.Time
	dirty       bool
	pendingFP   string
	pendingIDs  []string
	pendingHigh bool
	debounce    *time.Timer
}

// NeedsReview is true when the workspace has open issues, pressure, no
// successful summary, or a summary older than StaleAfter.
func (s Schedule) NeedsReview(now time.Time, st wsState, snap Snapshot) bool {
	if len(snap.OpenIssues) > 0 || len(snap.Pressure) > 0 {
		return true
	}
	return st.summaryAt.IsZero() || now.Sub(st.summaryAt) >= s.StaleAfter
}

// Decide schedules a full pass when the interval has elapsed and the
// workspace needs review. A fingerprint change, including one left dirty by
// a failed pass or by a trigger that arrived during a pass, runs after
// MinEarlyGap. A change inside the gap returns Wait and keeps the change.
func (s Schedule) Decide(now time.Time, st wsState, snap Snapshot) Decision {
	if st.lastAttempt.IsZero() || now.Sub(st.lastAttempt) >= s.Interval {
		if s.NeedsReview(now, st, snap) {
			return Decision{Run: true, Trigger: triggerScheduled}
		}
	}
	changed := st.dirty || (st.lastFP != "" && snap.Fingerprint != st.lastFP)
	if !changed {
		return Decision{}
	}
	if wait := s.earlyGap(now, st); wait > 0 {
		return Decision{Trigger: triggerChange, Wait: wait}
	}
	return Decision{Run: true, Trigger: triggerChange}
}

// DecideIssue schedules a pass for a material issue change.
// A new or raised warning or critical issue bypasses the early gap once
// when CriticalBypass is set. Other changes wait, and the caller keeps them.
func (s Schedule) DecideIssue(now time.Time, st wsState, high bool) Decision {
	if s.CriticalBypass && high {
		return Decision{Run: true, Trigger: triggerIssueChange, Bypass: true}
	}
	if wait := s.earlyGap(now, st); wait > 0 {
		return Decision{Trigger: triggerIssueChange, Wait: wait}
	}
	return Decision{Run: true, Trigger: triggerIssueChange}
}

func (s Schedule) earlyGap(now time.Time, st wsState) time.Duration {
	if s.MinEarlyGap <= 0 || st.lastAttempt.IsZero() {
		return 0
	}
	wait := time.Duration(0)
	if !st.lastEarly.IsZero() {
		if left := s.MinEarlyGap - now.Sub(st.lastEarly); left > wait {
			wait = left
		}
	}
	if left := s.MinEarlyGap - now.Sub(st.lastAttempt); left > wait {
		wait = left
	}
	if wait < 0 {
		return 0
	}
	return wait
}

// BuildSnapshot keeps issues and events for one workspace and cluster.
func BuildSnapshot(ws, cluster string, issues []issue.Issue, events []observe.EventRecord, now time.Time, window time.Duration) Snapshot {
	snap := Snapshot{Workspace: ws}
	for _, iss := range issues {
		issWS := iss.Workspace
		if strings.TrimSpace(issWS) == "" {
			issWS = ws
		}
		if issWS != ws || (cluster != "" && iss.Cluster != cluster) || iss.Status != issue.StatusOpen {
			continue
		}
		snap.OpenIssues = append(snap.OpenIssues, iss)
	}
	sort.Slice(snap.OpenIssues, func(i, j int) bool { return snap.OpenIssues[i].ID < snap.OpenIssues[j].ID })
	seen := map[string]bool{}
	cutoff := now.Add(-window)
	for _, ev := range events {
		evWS := ev.Workspace
		if strings.TrimSpace(evWS) == "" {
			evWS = ws
		}
		if evWS != ws || (cluster != "" && ev.Cluster != cluster) {
			continue
		}
		if !PressureReasons[ev.Reason] || ev.LastSeen.Before(cutoff) {
			continue
		}
		if !seen[ev.Reason] {
			seen[ev.Reason] = true
			snap.Pressure = append(snap.Pressure, ev.Reason)
		}
	}
	sort.Strings(snap.Pressure)
	snap.Fingerprint = fingerprint(snap)
	return snap
}

func fingerprint(s Snapshot) string {
	parts := make([]string, 0, len(s.OpenIssues)+len(s.Pressure))
	for _, iss := range s.OpenIssues {
		var count int32
		for _, ev := range iss.Events {
			if ev.Count > count {
				count = ev.Count
			}
		}
		parts = append(parts, "i:"+iss.ID+":"+string(iss.Severity)+":"+strconv.Itoa(bucket(count)))
	}
	for _, reason := range s.Pressure {
		parts = append(parts, "p:"+reason)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

func bucket(n int32) int {
	if n <= 0 {
		return 0
	}
	return bits.Len32(uint32(n))
}
