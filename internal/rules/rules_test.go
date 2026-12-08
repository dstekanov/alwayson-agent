package rules

import (
	"testing"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/controller"
)

func TestRulesStayOffUntilAnOperatorAddsOne(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	store := New(20, time.Hour, func() time.Time { return now })
	ev := controller.Summary{Reason: "BackOff", InvolvedNamespace: "shop", InvolvedKind: "Pod", InvolvedName: "shop-a", Message: "Back-off pulling image"}
	if _, ok := store.Apply("ws", "warning", "shop", ev); ok {
		t.Fatal("empty store matched")
	}
	if _, err := store.Add(Rule{Action: ActionSuppress, Workspace: "ws", Match: Match{}}, time.Minute); err == nil {
		t.Fatal("empty match was stored")
	}
	if _, err := store.Add(Rule{Action: ActionSuppress, Workspace: "ws", Reason: "broad", Match: Match{Namespace: "*"}}, time.Minute); err == nil {
		t.Fatal("wildcard was stored")
	}
	rule, err := store.Add(Rule{
		Action: ActionDowngrade, Workspace: "ws", Reason: "known image pull", Source: "operator",
		Match: Match{Namespace: "shop", Service: "shop", EventReason: "BackOff", Message: "pulling image"},
	}, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.Add(Rule{
		Action: ActionDowngrade, Workspace: "ws", Reason: "known image pull",
		Match: Match{Namespace: "shop", Service: "shop", EventReason: "BackOff", Message: "pulling image"},
	}, 30*time.Minute)
	if err != nil || again.ID != rule.ID {
		t.Fatalf("duplicate = %+v %v", again, err)
	}
	if _, err := store.Add(Rule{
		Action: ActionSuppress, Workspace: "ws", Reason: "conflict",
		Match: Match{Namespace: "shop", Service: "shop", EventReason: "BackOff", Message: "pulling image"},
	}, time.Minute); err == nil {
		t.Fatal("conflicting action was stored")
	}
	if _, ok := store.Apply("other", "warning", "shop", ev); ok {
		t.Fatal("cross-workspace rule matched")
	}
	if _, ok := store.Apply("ws", "critical", "shop", ev); ok {
		t.Fatal("critical event was suppressed")
	}
	if _, ok := store.Apply("ws", "warning", "", ev); ok {
		t.Fatal("unknown service was suppressed")
	}
	hit, ok := store.Apply("ws", "warning", "shop", ev)
	if !ok || hit.ID != rule.ID || hit.Hits != 1 {
		t.Fatalf("hit = %+v ok=%v", hit, ok)
	}
	other := ev
	other.Reason = "OOMKilled"
	if _, ok := store.Apply("ws", "warning", "shop", other); ok {
		t.Fatal("unmatched event was suppressed")
	}
	restart := New(20, time.Hour, func() time.Time { return now })
	if _, ok := restart.Apply("ws", "warning", "shop", ev); ok {
		t.Fatal("restart kept the rule")
	}
	later := New(20, time.Hour, func() time.Time { return now.Add(2 * time.Hour) })
	kept, err := later.Add(rule, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_ = kept
	store.now = func() time.Time { return now.Add(time.Hour) }
	if _, ok := store.Apply("ws", "warning", "shop", ev); ok {
		t.Fatal("expired rule still matched")
	}
	rows := store.Report("ws")
	if len(rows) != 1 || rows[0].Status != StatusExpired {
		t.Fatalf("report = %+v", rows)
	}
}

func TestParseOperatorRejectsABroadRule(t *testing.T) {
	if _, _, err := ParseOperator("ws", "suppress|30m|why|namespace=*"); err == nil {
		t.Fatal("wildcard parsed")
	}
	rule, ttl, err := ParseOperator("ws", "downgrade|30m|known image|namespace=shop,service=shop,event_reason=BackOff")
	if err != nil || ttl != 30*time.Minute || rule.Workspace != "ws" || rule.Match.Service != "shop" {
		t.Fatalf("rule=%+v ttl=%s err=%v", rule, ttl, err)
	}
}
