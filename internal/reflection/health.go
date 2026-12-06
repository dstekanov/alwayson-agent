package reflection

import (
	"encoding/json"
	"sync"
	"time"
)

// HealthStore is the process-local reflection record. A restart starts empty.
// Notes that remain in x-ray are not loaded back into this store.
type HealthStore struct {
	mu         sync.Mutex
	have       bool
	rec        HealthRecord
	fp         string
	staleAfter time.Duration
	now        func() time.Time
}

// NewHealthStore returns an empty store. get_health on it is unavailable.
func NewHealthStore() *HealthStore {
	return &HealthStore{staleAfter: 6 * time.Hour, now: time.Now}
}

// Configure sets the clock and the stale window used at read time.
func (h *HealthStore) Configure(now func() time.Time, staleAfter time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if now != nil {
		h.now = now
	}
	if staleAfter > 0 {
		h.staleAfter = staleAfter
	}
}

// NoteFingerprint records the latest snapshot so a later read can see drift.
func (h *HealthStore) NoteFingerprint(fp string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.fp = fp
	h.mu.Unlock()
}

// Put stores an attempt. A failed attempt keeps the previous summary.
func (h *HealthStore) Put(rec HealthRecord) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.have && !rec.Submitted && rec.SummarySource != "deterministic" {
		rec.Summary = h.rec.Summary
		rec.SummaryAt = h.rec.SummaryAt
		if rec.Fingerprint == "" {
			rec.Fingerprint = h.rec.Fingerprint
		}
	}
	if rec.WriteState == "" {
		rec.WriteState = writeNone
	}
	h.rec = rec
	h.have = true
}

// Health implements the MCP health source.
func (h *HealthStore) Health() (string, []map[string]any, string) {
	if h == nil {
		return statusUnavailable, nil, "reflection health is not configured"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.have {
		return statusUnavailable, nil, "no reflection pass has been attempted in this process"
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	status := DeriveStatus(h.rec, now, h.fp, h.staleAfter)
	return status, []map[string]any{viewRecord(h.rec, status)}, ""
}

// DeriveStatus applies a fixed order. A missing record is unavailable.
// An attempt that did not validate a submit is failed when no summary exists,
// and degraded when an older summary is kept. A validated submit with a tool
// failure, missing evidence, or a write that was partial, failed, or uncertain
// is degraded. A validated submit whose snapshot moved, whose fingerprint no
// longer matches, or whose summary is older than staleAfter is stale.
// The remaining case is reviewed. The word healthy is not a status.
func DeriveStatus(rec HealthRecord, now time.Time, currentFP string, staleAfter time.Duration) string {
	if rec.AttemptedAt.IsZero() && rec.Summary == "" && !rec.Submitted {
		return statusUnavailable
	}
	if !rec.Submitted {
		if rec.Summary == "" {
			return statusFailed
		}
		return statusDegraded
	}
	if !rec.EvidenceOK || rec.ToolError || rec.WriteState == writeUncertain || rec.WriteState == writePartial || rec.WriteState == writeFailed {
		return statusDegraded
	}
	if rec.SnapshotMoved || (currentFP != "" && rec.Fingerprint != "" && currentFP != rec.Fingerprint) {
		return statusStale
	}
	if staleAfter > 0 && !rec.SummaryAt.IsZero() && now.Sub(rec.SummaryAt) >= staleAfter {
		return statusStale
	}
	return statusReviewed
}

func viewRecord(rec HealthRecord, status string) map[string]any {
	body := map[string]any{
		"workspace":            rec.Workspace,
		"status":               status,
		"summary":              rec.Summary,
		"trigger":              rec.Trigger,
		"model":                rec.Model,
		"reported_model":       rec.ReportedModel,
		"prompt_status":        rec.PromptStatus,
		"prompt_version":       rec.PromptVersion,
		"prompt_hash":          rec.PromptHash,
		"prompt_source":        rec.PromptSource,
		"fingerprint":          rec.Fingerprint,
		"open_issues":          rec.OpenIssues,
		"submitted":            rec.Submitted,
		"evidence_ok":          rec.EvidenceOK,
		"tool_error":           rec.ToolError,
		"snapshot_moved":       rec.SnapshotMoved,
		"write_state":          rec.WriteState,
		"tool_calls":           rec.ToolCalls,
		"turns":                rec.Turns,
		"requests":             rec.Requests,
		"input_tokens":         rec.InputTokens,
		"output_tokens":        rec.OutputTokens,
		"estimated_cost_usd":   rec.EstimatedCost,
		"memory_written":       rec.MemoryWritten,
		"memory_uncertain":     rec.MemoryUncertain,
		"memory_failed":        rec.MemoryFailed,
		"memory_skipped":       rec.MemorySkipped,
		"memory_not_attempted": rec.MemoryNotAttempted,
		"summary_source":       rec.SummarySource,
		"trajectory":           rec.Trajectory,
		"last_error":           rec.AttemptError,
	}
	if !rec.SummaryAt.IsZero() {
		body["at"] = rec.SummaryAt.UTC().Format(time.RFC3339)
	}
	if !rec.AttemptedAt.IsZero() {
		body["last_attempt_at"] = rec.AttemptedAt.UTC().Format(time.RFC3339)
	}
	if rec.Duration > 0 {
		body["duration_ms"] = rec.Duration.Milliseconds()
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return map[string]any{"status": status}
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return map[string]any{"status": status}
	}
	return out
}
