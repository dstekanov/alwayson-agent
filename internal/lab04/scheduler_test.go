package lab04

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScheduleAndDuplicate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := make(chan string, 2)
	s := newScheduler(ctx, func(_ context.Context, id string) (string, error) {
		called <- id
		return `{"schema":"lab04-actor-cluster-report/v1","source":"ax-actor-kubernetes-mcp","observed_at":"2026-12-10T21:00:00Z","pods":{"total":1}}` + "\n", nil
	})
	first := s.schedule(30 * time.Millisecond)
	if !strings.Contains(first, "pending") {
		t.Fatal(first)
	}
	if !strings.Contains(first, "booked_at:") || !strings.Contains(first, "due_at:") {
		t.Fatal("missing booking timestamps:", first)
	}
	if got := s.schedule(time.Second); !strings.Contains(got, "Already scheduled") {
		t.Fatal(got)
	}
	select {
	case id := <-called:
		if !strings.Contains(first, id) {
			t.Fatal(id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not dispatched")
	}
	deadline := time.After(2 * time.Second)
	for {
		got, _ := s.Command("cluster report status")
		if strings.Contains(got, "completed") && strings.Contains(got, "ax-actor-kubernetes-mcp") {
			if !strings.Contains(got, "delivered_at:") || !strings.Contains(got, "observed_at:") {
				t.Fatal("missing delivery timestamps:", got)
			}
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

func TestNoDispatchBeforeDue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	s := newScheduler(ctx, func(_ context.Context, _ string) (string, error) {
		calls.Add(1)
		return `{"source":"ax-actor-kubernetes-mcp","observed_at":"2026-12-10T21:00:00Z"}`, nil
	})
	s.schedule(200 * time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("actor dispatched before due time")
	}
	select {
	case <-time.After(500 * time.Millisecond):
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one dispatch after due, got %d", calls.Load())
	}
}

func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{}, 1)
	s := newScheduler(ctx, func(_ context.Context, _ string) (string, error) {
		called <- struct{}{}
		return "", nil
	})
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
		t.Fatal("dispatched after cancellation")
	default:
	}
}

func TestValidateTaskName(t *testing.T) {
	if err := validateTaskName("lab04-sched-20261210-150405"); err != nil {
		t.Fatal(err)
	}
	if err := validateTaskName("Bad_Name"); err == nil {
		t.Fatal("expected invalid")
	}
}

func TestExtractObservedAt(t *testing.T) {
	got := extractObservedAt(`{"observed_at":"2026-12-10T21:05:00Z","source":"ax-actor-kubernetes-mcp"}`)
	if got != "2026-12-10T21:05:00Z" {
		t.Fatal(got)
	}
}
