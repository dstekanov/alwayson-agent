package reflection

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func TestCriticalAfterHealthyBypassesAndRejectsAFalseClaim(t *testing.T) {
	store := issue.NewStore()
	model := &scriptModel{fn: func(n int, req Request) (Response, error) {
		if n == 1 {
			return Response{Calls: []ToolCall{{Name: toolSubmit, Args: map[string]any{"health_summary": "The workspace is healthy."}}}}, nil
		}
		if !strings.Contains(req.Turns[0].Text, `"source":"snapshot"`) {
			t.Fatalf("facts missing: %s", req.Turns[0].Text)
		}
		return Response{Calls: []ToolCall{{Name: toolSubmit, Args: map[string]any{"health_summary": "The workspace is healthy."}}}}, nil
	}}
	runner := issueRunner(t, model, store)
	if _, err := runner.RunPass(context.Background(), triggerManual); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	opened := store.OpenOrAppend(labKey("", "BackOff", "web-0"), "proc", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "u1", Count: 2}, issue.Critical, now)
	if !opened.Created {
		t.Fatal("issue was not created")
	}
	waitFor(t, func() bool { return model.callCount() >= 3 })
	status, records, _ := runner.Health().Health()
	if status == statusReviewed {
		t.Fatalf("false healthy claim became reviewed: %+v", records)
	}
	summary, _ := records[0]["summary"].(string)
	if !strings.Contains(summary, "Degraded:") || !strings.Contains(summary, "web-0") || !strings.Contains(summary, opened.Issue.ID) {
		t.Fatalf("summary = %q record=%v calls=%d", summary, records[0], model.callCount())
	}
	if records[0]["summary_source"] != "deterministic" {
		t.Fatalf("source = %v", records[0]["summary_source"])
	}
}

func TestInfoChangeWaitsAndBurstDedups(t *testing.T) {
	store := issue.NewStore()
	model := &scriptModel{fn: func(int, Request) (Response, error) {
		return Response{Calls: []ToolCall{{Name: toolSubmit, Args: map[string]any{"health_summary": "One warning issue is open."}}}}, nil
	}}
	runner := issueRunner(t, model, store)
	runner.cfg.MinEarlyGap = time.Hour
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store.OpenOrAppend(labKey("web-0", "BackOff", "web-0"), "proc", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "u1", Count: 2}, issue.Warning, now)
	waitFor(t, func() bool { return model.callCount() >= 1 })
	before := model.callCount()
	store.OpenOrAppend(labKey("payments", "Quiet", "payments"), "proc", issue.ServiceInfo{Name: "payments"}, issue.EventRef{EventUID: "u2", Count: 2}, issue.Info, now)
	time.Sleep(80 * time.Millisecond)
	if model.callCount() != before {
		t.Fatalf("info change started a pass: %d -> %d", before, model.callCount())
	}
	runner.mu.Lock()
	pending := len(runner.state.pendingIDs)
	runner.mu.Unlock()
	if pending != 1 {
		t.Fatalf("pending = %d", pending)
	}
	emptyWS := labKey("web", "BackOff", "web")
	emptyWS.Workspace = ""
	store.OpenOrAppend(emptyWS, "proc", issue.ServiceInfo{Name: "web"}, issue.EventRef{EventUID: "u3", Count: 2}, issue.Warning, now)
	store.OpenOrAppend(labKey("web", "BackOff", "web"), "proc", issue.ServiceInfo{Name: "web"}, issue.EventRef{EventUID: "u4", Count: 2}, issue.Warning, now.Add(time.Second))
	waitFor(t, func() bool { return model.callCount() > before })
	snap := runner.snapshot()
	if len(snap.OpenIssues) < 3 {
		t.Fatalf("empty workspace was dropped: %+v", snap.OpenIssues)
	}
}

func TestFailedPassKeepsLaterChangesAndDoesNotOverlap(t *testing.T) {
	store := issue.NewStore()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var inflight, maxInflight int
	var mu sync.Mutex
	model := &scriptModel{fn: func(int, Request) (Response, error) {
		mu.Lock()
		inflight++
		if inflight > maxInflight {
			maxInflight = inflight
		}
		mu.Unlock()
		once.Do(func() { close(entered) })
		<-release
		mu.Lock()
		inflight--
		mu.Unlock()
		return Response{}, context.DeadlineExceeded
	}}
	runner := issueRunner(t, model, store)
	runner.cfg.IssueDebounce = 400 * time.Millisecond
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store.OpenOrAppend(labKey("web-0", "BackOff", "web-0"), "proc", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "u1", Count: 2}, issue.Critical, now)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("pass did not start")
	}
	second := store.OpenOrAppend(labKey("web", "Failed", "web"), "proc", issue.ServiceInfo{Name: "web"}, issue.EventRef{EventUID: "u2", Count: 2}, issue.Info, now)
	close(release)
	waitFor(t, func() bool {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		return !runner.running && containsID(runner.state.pendingIDs, second.Issue.ID)
	})
	if maxInflight != 1 {
		t.Fatalf("overlap = %d", maxInflight)
	}
	status, _, _ := runner.Health().Health()
	if status == statusReviewed {
		t.Fatal("failed pass was reviewed")
	}
}

func TestCancelDuringIssuePass(t *testing.T) {
	store := issue.NewStore()
	ctx, cancel := context.WithCancel(context.Background())
	model := &scriptModel{fn: func(int, Request) (Response, error) {
		cancel()
		return Response{}, context.Canceled
	}}
	runner := issueRunner(t, model, store)
	runner.ctx = ctx
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store.OpenOrAppend(labKey("web-0", "BackOff", "web-0"), "proc", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "u1", Count: 2}, issue.Critical, now)
	waitFor(t, func() bool {
		status, _, _ := runner.Health().Health()
		return status == statusFailed
	})
	if model.callCount() != 1 {
		t.Fatalf("calls = %d", model.callCount())
	}
}

func TestUsageNotesAreNotEvidence(t *testing.T) {
	notes := []xray.Note{{
		QN: "session//memory/usage", Text: `{"requests":9}`,
		Attrs: map[string]string{"workspace": "kind-alwayson-learn", "type": "usage", "memory_key": "usage:ns:ws:gemini-3.8-flash:2026-12-06:v1"},
	}}
	proj := projectNotes(toolSearch, "kind-alwayson-learn", "", "session", notes, 5, map[string]bool{"iss-1": true})
	if len(proj.Items) != 0 || proj.RejectedScope != 1 {
		t.Fatalf("projection = %+v", proj)
	}
}

func TestManualPassKeepsPendingIssueChanges(t *testing.T) {
	store := issue.NewStore()
	model := &scriptModel{fn: func(int, Request) (Response, error) {
		return Response{Calls: []ToolCall{{Name: toolSubmit, Args: map[string]any{"health_summary": "No open issues were returned."}}}}, nil
	}}
	runner := issueRunner(t, model, store)
	runner.mu.Lock()
	runner.state.pendingIDs = []string{"iss-9"}
	runner.mu.Unlock()
	if _, err := runner.RunPass(context.Background(), triggerManual); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	kept := containsID(runner.state.pendingIDs, "iss-9")
	runner.mu.Unlock()
	if !kept {
		t.Fatal("manual pass dropped the queued issue change")
	}
}

func TestEmptyServiceFallsBackInFacts(t *testing.T) {
	facts := FactsFromIssues("current", []issue.Issue{{
		ID: "iss-1", Severity: issue.Warning, Status: issue.StatusOpen,
		Key: issue.Key{}, Service: issue.ServiceInfo{Name: "web-0"},
	}})
	if len(facts.Services) != 1 || facts.Services[0] != "web-0" || len(facts.HighIDs) != 1 {
		t.Fatalf("facts = %+v", facts)
	}
}

func labKey(service, reason, name string) issue.Key {
	return issue.Key{
		Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:1", Service: service, Reason: reason,
		InvolvedKind: "Pod", InvolvedName: name,
	}
}

func issueRunner(t *testing.T, model *scriptModel, store *issue.Store) *Runner {
	t.Helper()
	runner := testRunner(t, model, &memFake{}, store, observe.NewEventLog(0), nil)
	runner.cfg.CriticalBypass = true
	runner.sched.CriticalBypass = true
	runner.cfg.IssueDebounce = 30 * time.Millisecond
	runner.cfg.MinEarlyGap = time.Hour
	store.OnChange(runner.NotifyIssueChange)
	t.Cleanup(runner.stopDebounce)
	return runner
}

func (m *scriptModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("condition was not met")
}
