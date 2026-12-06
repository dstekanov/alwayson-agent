package issue

import (
	"sync"
	"testing"
	"time"
)

func TestOpenOrAppendGroupsByServiceIncidentAndKeepsSeverity(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	key := Key{Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:1", Service: "web-0", Reason: "LearnHigh", InvolvedKind: "Pod", InvolvedNamespace: "alwayson-learn", InvolvedName: "web-0"}
	first, second := ref("uid-1", "10", 1, now), ref("uid-2", "11", 1, now.Add(time.Second))
	opened := s.OpenOrAppend(key, "proc-a", sampleService(), first, Warning, now)
	if !opened.Created || !opened.FirstUID || opened.Issue.ID != "iss-1" || opened.Issue.Ref() != "proc-a/iss-1" {
		t.Fatalf("opened = %+v", opened)
	}
	again := s.OpenOrAppend(key, "proc-a", sampleService(), second, Critical, now.Add(time.Second))
	if again.Created || !again.Appended || !again.FirstUID || again.Issue.ID != "iss-1" || again.Issue.Severity != Warning {
		t.Fatalf("append = %+v", again)
	}
	if len(again.Issue.Events) != 2 {
		t.Fatalf("occurrences = %d", len(again.Issue.Events))
	}
	other := key
	other.Reason = "LearnOther"
	split := s.OpenOrAppend(other, "proc-a", sampleService(), ref("uid-3", "1", 1, now), Warning, now)
	if !split.Created || split.Issue.ID != "iss-2" {
		t.Fatalf("different reason = %+v", split)
	}
	otherCluster := key
	otherCluster.Cluster = "https://127.0.0.1:2"
	remote := s.OpenOrAppend(otherCluster, "proc-a", sampleService(), ref("uid-1", "10", 1, now), Warning, now)
	if !remote.Created || remote.Issue.ID != "iss-3" {
		t.Fatalf("other cluster reused an issue: %+v", remote)
	}
}

func TestSeriesCountDoesNotRegressOrInflateOnTheSameEvidence(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "LearnHigh", InvolvedKind: "Pod", InvolvedName: "web-0"}
	opened := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "10", 1, now), Warning, now)
	raised := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "2", 4, now.Add(time.Second)), Warning, now)
	if !raised.Appended || raised.FirstUID || len(raised.Issue.Events) != 2 {
		t.Fatalf("raise = %+v events=%d", raised, len(raised.Issue.Events))
	}
	if raised.Issue.Events[1].ResourceVersion != "2" || raised.Issue.Events[1].Count != 4 {
		t.Fatalf("raised ref = %+v", raised.Issue.Events[1])
	}
	dup := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "999", 4, now.Add(2*time.Second)), Warning, now)
	if !dup.Duplicate || dup.Appended || len(dup.Issue.Events) != 2 {
		t.Fatalf("duplicate resourceVersion = %+v", dup)
	}
	if dup.Issue.Events[0].ResourceVersion != "10" || dup.Issue.Events[0].Count != 1 {
		t.Fatalf("opening evidence changed: %+v", dup.Issue.Events[0])
	}
	stale := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "1000", 2, now.Add(3*time.Second)), Warning, now)
	if !stale.Stale || stale.Appended || len(stale.Issue.Events) != 2 {
		t.Fatalf("stale = %+v", stale)
	}
	if stale.Issue.Events[1].Count != 4 {
		t.Fatalf("count regressed to %d", stale.Issue.Events[1].Count)
	}
	if opened.Issue.ID != raised.Issue.ID {
		t.Fatal("raise opened a second issue")
	}
}

func TestEventHistoryKeepsTheFirstOccurrence(t *testing.T) {
	s := NewStoreLimits(10, 3)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "R", InvolvedKind: "Pod", InvolvedName: "web-0"}
	for i := 1; i <= 5; i++ {
		s.OpenOrAppend(key, "proc", sampleService(), ref("uid-"+string(rune('a'+i-1)), "1", 1, now), Warning, now)
	}
	got, ok := s.Get("iss-1")
	if !ok || len(got.Events) != 3 {
		t.Fatalf("history = %+v", got.Events)
	}
	if got.Events[0].EventUID != "uid-a" || got.Events[len(got.Events)-1].EventUID != "uid-e" {
		t.Fatalf("history endpoints = %+v", got.Events)
	}
}

func TestStoreFullDoesNotCloseAnIssue(t *testing.T) {
	s := NewStoreLimits(1, 8)
	now := time.Now()
	a := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "R", InvolvedKind: "Pod", InvolvedName: "web-0"}
	b := a
	b.Service = "web"
	b.InvolvedName = "web"
	if res := s.OpenOrAppend(a, "proc", sampleService(), ref("uid-a", "1", 1, now), Warning, now); !res.Created {
		t.Fatal(res)
	}
	full := s.OpenOrAppend(b, "proc", sampleService(), ref("uid-b", "1", 1, now), Warning, now)
	if !full.Full || full.Created {
		t.Fatalf("full = %+v", full)
	}
	if _, ok := s.Get("iss-1"); !ok || len(s.List()) != 1 {
		t.Fatalf("store = %+v", s.List())
	}
}

func TestReturnedIssueIsACopy(t *testing.T) {
	s := NewStore()
	now := time.Now()
	key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "R", InvolvedKind: "Pod", InvolvedName: "web-0"}
	res := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "1", 1, now), Warning, now)
	res.Issue.Events = append(res.Issue.Events, EventRef{EventUID: "mutated"})
	res.Issue.Service.Downstream = append(res.Issue.Service.Downstream, "mutated")
	got, _ := s.Get("iss-1")
	if len(got.Events) != 1 || len(got.Service.Downstream) != 1 || got.Service.Downstream[0] != "payments" {
		t.Fatalf("store changed: %+v", got)
	}
}

func TestRecordMemoryDoesNotChangeTheCount(t *testing.T) {
	s := NewStore()
	now := time.Now()
	key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "R", InvolvedKind: "Pod", InvolvedName: "web-0"}
	s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "1", 4, now), Critical, now)
	got, ok := s.RecordMemory("iss-1", "uid-1", 4, MemoryDegraded)
	if !ok || got.Events[0].Count != 4 || got.Events[0].FactMemory != MemoryDegraded || got.Memory != MemoryDegraded {
		t.Fatalf("memory = %+v", got)
	}
	noted, ok := s.RecordNote("iss-1", MemoryStored)
	if !ok || noted.Memory != MemoryDegraded || noted.NoteMemory != MemoryStored {
		t.Fatalf("note did not keep the fact failure: %+v", noted)
	}
}

func TestApplyDecisionIsConditionalOnGeneration(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "LearnHigh", InvolvedKind: "Pod", InvolvedName: "web-0"}
	opened := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "1", 1, now), Warning, now)
	if opened.Issue.Generation != 1 || opened.Issue.StartingSeverity != Warning {
		t.Fatalf("opened = %+v", opened.Issue)
	}
	updated, status := s.ApplyDecision(opened.Issue.ID, 1, DecisionUpdate{
		State: DecisionApplied, Verdict: Info, Severity: Warning,
		Probability: Measured{Value: 0.2, OK: true}, Confidence: Measured{Value: 0.2, OK: true},
	}, now.Add(time.Second))
	if status != ApplyWritten || updated.Severity != Warning || updated.StartingSeverity != Warning {
		t.Fatalf("status=%v issue=%+v", status, updated)
	}
	if updated.StartingSeverity != Warning || updated.Decision.Probability.Value != 0.2 || !updated.Decision.Confidence.OK {
		t.Fatalf("starting rank changed: %+v", updated)
	}
	again, status := s.ApplyDecision(opened.Issue.ID, 1, DecisionUpdate{State: DecisionApplied, Severity: Critical, Verdict: Critical}, now)
	if status != ApplySettled || again.Severity != Warning {
		t.Fatalf("second write status=%v severity=%s", status, again.Severity)
	}
	appended := s.OpenOrAppend(key, "proc", sampleService(), ref("uid-1", "2", 4, now), Critical, now)
	if appended.Issue.Generation != 2 || appended.Issue.Severity != Warning || appended.Issue.StartingSeverity != Warning {
		t.Fatalf("append = %+v", appended.Issue)
	}
	late, status := s.ApplyDecision(opened.Issue.ID, 1, DecisionUpdate{State: DecisionApplied, Severity: Critical, Verdict: Critical}, now)
	if status != ApplyStale || late.Severity != Warning || late.Generation != 2 {
		t.Fatalf("stale status=%v issue=%+v", status, late)
	}
}

func TestConcurrentOpenAndList(t *testing.T) {
	s := NewStore()
	now := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "R", InvolvedKind: "Pod", InvolvedName: "web-0"}
			ev := ref("uid", "1", int32(i+1), now)
			if i%2 == 0 {
				key.Reason = "Other"
				ev.EventUID = "other"
			}
			s.OpenOrAppend(key, "proc", sampleService(), ev, Warning, now)
			_ = s.List()
		}(i)
	}
	wg.Wait()
	if len(s.List()) != 2 {
		t.Fatalf("issues = %d", len(s.List()))
	}
}

func ref(uid, rv string, count int32, at time.Time) EventRef {
	return EventRef{EventUID: uid, ResourceVersion: rv, Count: count, At: at, Reason: "LearnHigh", Note: "note"}
}

func sampleService() ServiceInfo {
	return ServiceInfo{Name: "web-0", QN: "catalog//catalog.catalog.json::web-0", Team: "learn", Tier: 1, TierKnown: true, Blast: 0.4, BlastKnown: true, Downstream: []string{"payments"}}
}
