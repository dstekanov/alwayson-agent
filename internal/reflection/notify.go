package reflection

import (
	"strings"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/issue"
)

// NotifyIssueChange queues one material change. Bursts share one debounce.
// A new or raised warning or critical issue can bypass the early gap once.
// Lower-priority changes wait through the gap and through an active pass.
func (r *Runner) NotifyIssueChange(ev issue.ChangeEvent) {
	if r == nil {
		return
	}
	ws := strings.TrimSpace(ev.Workspace)
	if ws == "" {
		ws = r.cfg.Workspace
	}
	if ws != r.cfg.Workspace {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ev.IssueIDs {
		id = strings.TrimSpace(id)
		if id == "" || containsID(r.state.pendingIDs, id) {
			continue
		}
		r.state.pendingIDs = append(r.state.pendingIDs, id)
	}
	if ev.BypassesGap() {
		r.state.pendingHigh = true
	}
	r.armDebounce(r.cfg.IssueDebounce)
}

func containsID(ids []string, id string) bool {
	for _, have := range ids {
		if have == id {
			return true
		}
	}
	return false
}

func (r *Runner) armDebounce(delay time.Duration) {
	if delay <= 0 {
		delay = 45 * time.Second
	}
	if r.state.debounce != nil {
		r.state.debounce.Stop()
	}
	r.state.debounce = time.AfterFunc(delay, func() { r.flushIssueChanges() })
}

func (r *Runner) flushIssueChanges() {
	if r == nil {
		return
	}
	snap := r.snapshot()
	now := r.cfg.Now()
	r.mu.Lock()
	ids := append([]string(nil), r.state.pendingIDs...)
	if len(ids) == 0 {
		r.mu.Unlock()
		return
	}
	d := r.sched.DecideIssue(now, r.state, r.state.pendingHigh)
	if !d.Run {
		wait := d.Wait
		if wait <= 0 {
			wait = r.cfg.IssueDebounce
		}
		r.armDebounce(wait)
		r.mu.Unlock()
		r.log.Info().Str("workspace", r.cfg.Workspace).Str("trigger", triggerIssueChange).Strs("issue_ids", ids).Dur("wait", wait).Msg("reflection issue change queued")
		return
	}
	if r.running {
		r.armDebounce(r.cfg.IssueDebounce)
		r.mu.Unlock()
		return
	}
	r.running = true
	r.state.lastAttempt = now
	r.state.lastEarly = now
	r.state.pendingIDs = nil
	r.state.pendingHigh = false
	r.mu.Unlock()
	r.log.Info().Str("workspace", r.cfg.Workspace).Str("trigger", triggerIssueChange).Strs("issue_ids", ids).Bool("critical_bypass", d.Bypass).Int("open_issues", len(snap.OpenIssues)).Msg("reflection pass starting")
	rec := r.pass(r.runCtx(), triggerIssueChange, snap)
	r.finish(rec, snap)
	r.mu.Lock()
	if len(r.state.pendingIDs) > 0 || r.state.pendingHigh {
		r.armDebounce(r.cfg.IssueDebounce)
	}
	r.mu.Unlock()
}

func (r *Runner) stopDebounce() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.state.debounce != nil {
		r.state.debounce.Stop()
		r.state.debounce = nil
	}
	r.mu.Unlock()
}
