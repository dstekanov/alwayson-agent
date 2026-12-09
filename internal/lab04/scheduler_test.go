package lab04

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestScheduleAndDuplicate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := make(chan string, 2)
	s := newScheduler(ctx, func(_ context.Context, id string) error { called <- id; return nil })
	first := s.schedule(30 * time.Millisecond)
	if !strings.Contains(first, "pending") {
		t.Fatal(first)
	}
	if got := s.schedule(time.Second); !strings.Contains(got, "Already scheduled") {
		t.Fatal(got)
	}
	select {
	case id := <-called:
		if !strings.Contains(first, id) {
			t.Fatal(id)
		}
	case <-time.After(time.Second):
		t.Fatal("not submitted")
	}
	deadline := time.After(time.Second)
	for {
		got, _ := s.Command("cluster report status")
		if strings.Contains(got, "submitted;") {
			break
		}
		select {
		case <-deadline:
			t.Fatal(got)
		case <-time.After(time.Millisecond):
		}
	}
	if _, ok := s.Command("delete tasks"); ok {
		t.Fatal("unexpected command accepted")
	}
}
func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{}, 1)
	s := newScheduler(ctx, func(_ context.Context, _ string) error { called <- struct{}{}; return nil })
	s.schedule(time.Second)
	cancel()
	deadline := time.After(time.Second)
	for {
		got, _ := s.Command("cluster report status")
		if strings.Contains(got, "cancelled") {
			break
		}
		select {
		case <-deadline:
			t.Fatal(got)
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case <-called:
		t.Fatal("submitted after cancellation")
	default:
	}
}
func TestReportAndManifest(t *testing.T) {
	raw := []byte(`{"items":[{"status":{"phase":"Running"}},{"status":{"phase":"Pending"}},{"status":{"phase":"Running"}}]}`)
	summary, err := report(raw, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), `"Running": 2`) || !strings.Contains(string(summary), `"total_pods": 3`) {
		t.Fatal(string(summary))
	}
	if _, err := report([]byte(`{}`), time.Now()); err == nil {
		t.Fatal("missing items accepted")
	}
	data, err := manifest("lab04-report-1", summary)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err = json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["kind"] != "Task" || !strings.Contains(string(data), runnerImage) || strings.Contains(string(data), "TOKEN") {
		t.Fatal(string(data))
	}
}
