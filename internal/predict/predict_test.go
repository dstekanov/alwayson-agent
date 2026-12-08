package predict

import (
	"testing"
	"time"
)

func TestBaselineCountsRecurrenceAndDoesNotInventAProbability(t *testing.T) {
	base := NewBaseline(time.Hour, 3, time.Hour)
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	observe := func(uid string, at time.Time) {
		base.Observe("ws", "c", "shop", "BackOff", uid, at)
	}
	observe("e1", start)
	observe("e2", start.Add(time.Minute))
	early := base.List("ws", "c", start.Add(2*time.Minute))
	if len(early) != 1 || early[0].Status != StatusInsufficient || early[0].Likelihood != LikelihoodUnknown {
		t.Fatalf("early = %+v", early)
	}
	observe("e3", start.Add(2*time.Minute))
	got := base.List("ws", "c", start.Add(3*time.Minute))
	if len(got) != 1 || got[0].Status != StatusActive || got[0].Observed != 3 || got[0].Basis != BasisObserved {
		t.Fatalf("active = %+v", got)
	}
	base.Observe("other", "c", "shop", "BackOff", "foreign", start)
	if rows := base.List("ws", "c", start.Add(3*time.Minute)); len(rows) != 1 || rows[0].Observed != 3 {
		t.Fatalf("tenant leak = %+v", rows)
	}
	base.Observe("ws", "c", "payments", "BackOff", "p1", start)
	if rows := base.List("ws", "c", start); len(rows) != 2 {
		t.Fatalf("changed service = %+v", rows)
	}
	held := base.List("ws", "c", start.Add(3*time.Hour))
	active := 0
	for _, row := range held {
		if row.Service == "shop" && row.Status == StatusActive {
			active++
		}
	}
	if active != 0 {
		t.Fatalf("held-out window still active: %+v", held)
	}
}

func TestControlHasNoPattern(t *testing.T) {
	base := NewBaseline(time.Hour, 3, time.Hour)
	base.Observe("ws", "c", "shop", "Started", "once", time.Now())
	rows := base.List("ws", "c", time.Now())
	if len(rows) != 1 || rows[0].Status != StatusInsufficient {
		t.Fatalf("control = %+v", rows)
	}
}
