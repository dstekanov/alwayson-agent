package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/version"
)

func TestIssuesPageAcrossMultipleMatches(t *testing.T) {
	store := issue.NewStore()
	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	svc := issue.ServiceInfo{Name: "web-0", QN: "qn", Team: "learn", Tier: 1, TierKnown: true, Blast: 0.4, BlastKnown: true}
	unknown := svc
	unknown.Name = "plain"
	unknown.TierKnown = false
	unknown.BlastKnown = false
	unknown.Blast = 0
	store.OpenOrAppend(issue.Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "A", InvolvedKind: "Pod", InvolvedName: "web-0"}, "proc", svc, issue.EventRef{EventUID: "u1", Count: 1, At: now}, issue.Warning, now)
	store.OpenOrAppend(issue.Key{Workspace: "ws", Cluster: "c", Service: "web", Reason: "A", InvolvedKind: "Pod", InvolvedName: "web"}, "proc", issue.ServiceInfo{Name: "web", Tier: 2, TierKnown: true, Blast: 0.5, BlastKnown: true}, issue.EventRef{EventUID: "u2", Count: 4, At: now.Add(time.Minute)}, issue.Critical, now.Add(time.Minute))
	store.OpenOrAppend(issue.Key{Workspace: "ws", Cluster: "c", Service: "plain", Reason: "A", InvolvedKind: "Pod", InvolvedName: "plain"}, "proc", unknown, issue.EventRef{EventUID: "u3", Count: 1, At: now.Add(2 * time.Minute)}, issue.Warning, now.Add(2*time.Minute))

	s := &Server{src: Sources{Issues: store}}
	_, first, err := s.getIssues(nil, nil, issueArgs{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 3 || first.NextOffset != 1 || len(first.Issues) != 1 || first.Issues[0]["severity"] != "critical" {
		t.Fatalf("first page = %+v", first)
	}
	_, second, err := s.getIssues(nil, nil, issueArgs{Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Total != 3 || second.NextOffset != 2 || len(second.Issues) != 1 || second.Issues[0]["issue_id"] == first.Issues[0]["issue_id"] {
		t.Fatalf("second page = %+v", second)
	}
	_, last, err := s.getIssues(nil, nil, issueArgs{Limit: 1, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if last.Total != 3 || last.NextOffset != 0 || len(last.Issues) != 1 {
		t.Fatalf("last page = %+v", last)
	}
	_, closed, err := s.getIssues(nil, nil, issueArgs{Status: "closed"})
	if err != nil || closed.Total != 0 || len(closed.Issues) != 0 {
		t.Fatalf("closed = %+v err=%v", closed, err)
	}
	if _, _, err := s.getIssues(nil, nil, issueArgs{Status: "nope"}); err == nil {
		t.Fatal("invalid status was accepted")
	}
	if _, _, err := s.getIssues(nil, nil, issueArgs{Since: "15m"}); err == nil || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("relative time error = %v", err)
	}
	_, tiered, err := s.getIssues(nil, nil, issueArgs{Tier: []int{1}})
	if err != nil || tiered.Total != 1 || tiered.Issues[0]["service"] != "web-0" {
		t.Fatalf("tier = %+v err=%v", tiered, err)
	}
	_, blast, err := s.getIssues(nil, nil, issueArgs{MinBlast: floatPtr(0.5)})
	if err != nil || blast.Total != 1 || blast.Issues[0]["service"] != "web" {
		t.Fatalf("blast = %+v err=%v", blast, err)
	}
	_, plain, err := s.getIssues(nil, nil, issueArgs{Service: []string{"plain"}})
	if err != nil || plain.Total != 1 {
		t.Fatalf("plain = %+v err=%v", plain, err)
	}
	if _, ok := plain.Issues[0]["blast_radius"]; ok {
		t.Fatal("unknown blast was returned as a number")
	}
	if _, ok := plain.Issues[0]["tier"]; ok {
		t.Fatal("unknown tier was returned as a number")
	}
	_, projected, err := s.getIssues(nil, nil, issueArgs{IssueID: "iss-1", Fields: []string{"issue_id", "issue_ref"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(projected.Issues) != 1 || projected.Issues[0]["issue_ref"] != "proc/iss-1" || projected.Issues[0]["severity"] != nil {
		t.Fatalf("projection = %+v", projected.Issues)
	}
	if _, _, err := s.getIssues(nil, nil, issueArgs{Limit: 101}); err == nil {
		t.Fatal("limit 101 was accepted")
	}
}

func TestIssuesRoundTripPagesTwoRecords(t *testing.T) {
	store := issue.NewStore()
	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	store.OpenOrAppend(issue.Key{Workspace: "ws", Cluster: "c", Service: "web-0", Reason: "A", InvolvedKind: "Pod", InvolvedName: "web-0"}, "proc", issue.ServiceInfo{Name: "web-0", Blast: 0.4, BlastKnown: true}, issue.EventRef{EventUID: "u1", Count: 1, At: now}, issue.Warning, now)
	store.OpenOrAppend(issue.Key{Workspace: "ws", Cluster: "c", Service: "web", Reason: "A", InvolvedKind: "Pod", InvolvedName: "web"}, "proc", issue.ServiceInfo{Name: "web", Blast: 0.2, BlastKnown: true}, issue.EventRef{EventUID: "u2", Count: 1, At: now}, issue.Warning, now.Add(time.Second))
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{Issues: store})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	res, err := mgr.CallTool(ctx, "local", "get_issues", map[string]any{"limit": 1})
	if err != nil {
		t.Fatal(err)
	}
	body := toolBody(t, res.StructuredContent)
	if body["total"] != float64(2) || body["next_offset"] != float64(1) || len(body["issues"].([]any)) != 1 {
		t.Fatalf("page = %+v", body)
	}
	res, err = mgr.CallTool(ctx, "local", "get_issues", map[string]any{"limit": 1, "offset": 1})
	if err != nil {
		t.Fatal(err)
	}
	next := toolBody(t, res.StructuredContent)
	if next["total"] != float64(2) || next["next_offset"] != nil || len(next["issues"].([]any)) != 1 {
		t.Fatalf("next = %+v", next)
	}
	if next["issues"].([]any)[0].(map[string]any)["issue_id"] == body["issues"].([]any)[0].(map[string]any)["issue_id"] {
		t.Fatal("pages returned the same issue")
	}
}

func toolBody(t *testing.T, raw any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestEmptySourcesReturnANote(t *testing.T) {
	s := &Server{}
	_, issues, err := s.getIssues(nil, nil, issueArgs{})
	if err != nil || issues.Note == "" || len(issues.Issues) != 0 {
		t.Fatalf("issues = %+v err=%v", issues, err)
	}
	_, events, err := s.getEvents(nil, nil, eventArgs{})
	if err != nil || events.Note == "" {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	_, services, err := s.getServices(nil, nil, serviceArgs{})
	if err != nil || services.Note == "" {
		t.Fatalf("services = %+v err=%v", services, err)
	}
}

func floatPtr(v float64) *float64 { return &v }
