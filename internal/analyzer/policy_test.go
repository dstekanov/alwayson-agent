package analyzer

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/knowledge"
)

func TestPolicyOmitsStatementBlastAndSeverity(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	notes := []knowledge.Note{{
		QN: "session//memory/a", Text: "pattern: shop image pulls fail closed",
		Attrs: map[string]string{
			"type": "reflection", "memory_kind": "pattern", "memory_key": "reflection:shop-pull",
			"workspace": "ws", "cluster": "c", "about": "shop", "status": "active", "check_status": "passed",
			"verified": "true", "generation": "1", "evidence": "uid-a", "fresh_until": now.Add(time.Hour).Format(time.RFC3339),
		},
	}}
	iss := issue.Issue{
		ID: "iss-b", Workspace: "ws", Cluster: "c", Generation: 1,
		Key:              issue.Key{Workspace: "ws", Cluster: "c", Service: "shop", Reason: "Failed", InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "shop-1"},
		Service:          issue.ServiceInfo{Name: "shop", Blast: 0.9, BlastKnown: true},
		Events:           []issue.EventRef{{EventUID: "uid-b", Reason: "Failed", Note: "Back-off pulling image", Count: 1}},
		StartingSeverity: issue.Warning,
	}
	with := PolicyFromNotes(notes, iss, now)
	input, err := buildInput(iss, nil, with)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(input)
	text := string(raw)
	if !strings.Contains(text, knowledge.EffectRepeat) || strings.Contains(text, "shop image pulls") || strings.Contains(text, "blast") || strings.Contains(text, "starting") {
		t.Fatalf("payload = %s", text)
	}
	control, err := buildInput(iss, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(control.Policy) != 0 || len(input.Policy) != 1 {
		t.Fatalf("with=%d control=%d", len(input.Policy), len(control.Policy))
	}
	if input.Policy[0].Verification != "passed" {
		t.Fatalf("policy = %+v", input.Policy)
	}
}
