package issue

import (
	"testing"
	"time"
)

func TestOnChangeSkipsAppendAndFiresMaterialChanges(t *testing.T) {
	s := NewStore()
	var got []ChangeEvent
	s.OnChange(func(ev ChangeEvent) { got = append(got, ev) })
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	key := Key{Workspace: "lab", Service: "", Reason: "BackOff", InvolvedKind: "Pod", InvolvedName: "web-0"}
	opened := s.OpenOrAppend(key, "proc", ServiceInfo{Name: "web-0"}, EventRef{EventUID: "u1", Count: 2, At: now}, Warning, now)
	if !opened.Created || len(got) != 1 || got[0].Kind != ChangeOpened || got[0].Severity != Warning {
		t.Fatalf("open = %+v events=%+v", opened, got)
	}
	if ServiceName(opened.Issue) != "web-0" {
		t.Fatal(ServiceName(opened.Issue))
	}
	updated, status := s.ApplyDecision(opened.Issue.ID, opened.Issue.Generation, DecisionUpdate{
		State: DecisionApplied, Verdict: Critical, Severity: Critical,
	}, now.Add(2*time.Second))
	if status != ApplyWritten || updated.Severity != Critical || len(got) != 2 || !got[1].BypassesGap() || got[1].From != Warning || got[1].To != Critical {
		t.Fatalf("severity = %+v status=%d events=%+v", updated, status, got)
	}
	again := s.OpenOrAppend(key, "proc", ServiceInfo{Name: "web-0"}, EventRef{EventUID: "u1", Count: 4, At: now}, Warning, now.Add(time.Second))
	if !again.Appended || again.Created || len(got) != 2 {
		t.Fatalf("append notified: %+v events=%d", again, len(got))
	}
	if !again.Issue.Changed.Equal(now.Add(2 * time.Second)) {
		t.Fatal("append moved the material timestamp")
	}
	info, infoStatus := s.ApplyDecision(opened.Issue.ID, again.Issue.Generation, DecisionUpdate{
		State: DecisionApplied, Verdict: Info, Severity: Info,
	}, now.Add(3*time.Second))
	if infoStatus != ApplySettled || info.Severity != Critical || len(got) != 2 {
		t.Fatalf("second decision notified: status=%d events=%d", infoStatus, len(got))
	}
	other := s.OpenOrAppend(Key{Workspace: "lab", Service: "payments", Reason: "Quiet", InvolvedKind: "Pod", InvolvedName: "payments"}, "proc", ServiceInfo{Name: "payments"}, EventRef{EventUID: "u2", Count: 2}, Info, now)
	if !other.Created || got[len(got)-1].BypassesGap() {
		t.Fatal("info open bypassed the gap")
	}
	closed, ok := s.Close(other.Issue.ID, now.Add(time.Minute))
	if !ok || closed.Status != StatusClosed || got[len(got)-1].Kind != ChangeClosed {
		t.Fatalf("close = %+v ok=%v", closed, ok)
	}
	_, _, ok = s.Merge(opened.Issue.ID, other.Issue.ID, now)
	if ok {
		t.Fatal("merged a closed issue")
	}
	third := s.OpenOrAppend(Key{Workspace: "lab", Service: "web", Reason: "X", InvolvedKind: "Pod", InvolvedName: "web"}, "proc", ServiceInfo{Name: "web"}, EventRef{EventUID: "u3", Count: 2}, Warning, now)
	src, dst, ok := s.Merge(opened.Issue.ID, third.Issue.ID, now.Add(2*time.Minute))
	if !ok || src.Status != StatusMerged || dst.Status != StatusOpen || got[len(got)-1].Kind != ChangeMerged || len(got[len(got)-1].IssueIDs) != 2 {
		t.Fatalf("merge src=%s dst=%s ok=%v ev=%+v", src.Status, dst.Status, ok, got[len(got)-1])
	}
}
