package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestTinyCapBlocksAndResets(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 4, 30, 0, time.UTC)
	tr := New(Config{
		Defaults: Limit{RPM: 1, TPM: 10, RPD: 2},
		Now:      func() time.Time { return now },
		Log:      zerolog.Nop(),
	})
	lease, err := tr.Begin("gemini-3.8-flash", ComponentChat, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 4); err != nil {
		t.Fatal(err)
	}
	in, out, think := int64(3), int64(1), int64(2)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think, ProviderModel: "models/gemini-3.8-flash"})
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 4); err == nil {
		t.Fatal("settled request was allowed inside the minute")
	} else {
		var cap *CapError
		if !errors.As(err, &cap) || cap.Limit != "rpm" || !cap.Reset.Equal(now.Truncate(time.Minute).Add(time.Minute)) {
			t.Fatalf("cap = %+v", err)
		}
	}
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	snap := tr.Snapshot()
	if len(snap.Models) != 1 || snap.Models[0].Requests != 1 || snap.Models[0].Input != 3 || snap.Models[0].Output != 1 || snap.Models[0].Thinking != 2 {
		t.Fatalf("snapshot = %+v", snap.Models)
	}
	if snap.Models[0].CostStatus != "estimated" || snap.Models[0].CostUSD == nil {
		t.Fatalf("cost = %+v", snap.Models[0])
	}
	now = now.Add(time.Minute)
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 4); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseDoesNotCountAndSettleIsOnce(t *testing.T) {
	tr := New(Config{Defaults: Limit{RPM: 2}, Now: func() time.Time { return time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC) }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-decision-1", ComponentDecision, 100)
	if err != nil {
		t.Fatal(err)
	}
	tr.Release(lease)
	tr.Release(lease)
	in := int64(10)
	out := int64(0)
	think := int64(0)
	again, err := tr.Begin("gemini-decision-1", ComponentDecision, 100)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(again, Actual{Input: &in, Output: &out, Thinking: &think})
	snap := tr.Snapshot()
	if snap.Models[0].Requests != 1 || snap.Models[0].Input != 10 || snap.Models[0].CostStatus != "estimated" {
		t.Fatalf("snapshot = %+v", snap.Models[0])
	}
}

func TestUnknownModelIsNotPriced(t *testing.T) {
	tr := New(Config{Now: func() time.Time { return time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC) }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3.8-live", ComponentVoice, 0)
	if err != nil {
		t.Fatal(err)
	}
	in, out := int64(5), int64(5)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Voice: time.Second, AudioBytes: 80})
	snap := tr.Snapshot()
	if snap.Models[0].CostStatus != "unknown" || snap.Models[0].CostUSD != nil || snap.Models[0].VoiceSeconds != 1 || snap.Models[0].AudioBytes != 80 {
		t.Fatalf("snapshot = %+v", snap.Models[0])
	}
	if snap.PriceTable != PriceTable {
		t.Fatal(snap.PriceTable)
	}
}

func TestSettledCapDoesNotReserveInFlightCalls(t *testing.T) {
	tr := New(Config{Defaults: Limit{RPM: 1}, Now: func() time.Time { return time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC) }, Log: zerolog.Nop()})
	var okN int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := tr.Begin("gemini-3.8-flash", ComponentReflection, 1)
			if err == nil {
				mu.Lock()
				okN++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if okN != 16 {
		t.Fatalf("in-flight begins = %d", okN)
	}
	in, out, think := int64(1), int64(0), int64(0)
	tr.Finish(Lease{id: 1, model: "gemini-3.8-flash", component: ComponentReflection}, Actual{Input: &in, Output: &out, Thinking: &think})
	if _, err := tr.Begin("gemini-3.8-flash", ComponentReflection, 1); err == nil {
		t.Fatal("settled request did not hit rpm")
	}
}

func TestVersionedSnapshotsDoNotSum(t *testing.T) {
	mem := &fakeMem{}
	now := time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "alwayson-learn", Workspace: "lab", Writer: "p1", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3.8-flash", ComponentReflection, 1)
	if err != nil {
		t.Fatal(err)
	}
	in, out, think := int64(4), int64(1), int64(1)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	lease, err = tr.Begin("gemini-3.8-flash", ComponentReflection, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mem.notes) != 2 {
		t.Fatalf("notes = %d", len(mem.notes))
	}
	next := New(Config{Namespace: "alwayson-learn", Workspace: "lab", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	if err := next.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := next.Snapshot()
	if snap.Models[0].Requests != 2 || snap.Models[0].Input != 8 || snap.Models[0].Version != 2 || snap.Source != "xray" {
		t.Fatalf("loaded = %+v source=%s", snap.Models, snap.Source)
	}
}

func TestAmbiguousVersionIsNotSummed(t *testing.T) {
	mem := &fakeMem{}
	now := time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	in, out, think := int64(1), int64(1), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	clone := mem.notes[0]
	clone.Text = `{"schema":1,"namespace":"ns","workspace":"ws","model":"gemini-3.8-flash","day":"2026-12-06","version":1,"components":{"chat":{"requests":9,"errors":0,"input_tokens":9,"output_tokens":9,"thinking_tokens":0}}}`
	clone.Attrs = copyAttrs(clone.Attrs)
	sum := sha256Hex(clone.Text)
	clone.Attrs["usage_hash"] = sum
	mem.notes = append(mem.notes, clone)
	next := New(Config{Namespace: "ns", Workspace: "ws", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	if err := next.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := next.Snapshot()
	if snap.Source != "ambiguous" {
		t.Fatalf("source=%s models=%+v", snap.Source, snap.Models)
	}
	for _, model := range snap.Models {
		if model.Requests != 0 {
			t.Fatalf("ambiguous snapshot was summed: %+v", model)
		}
	}
}

func TestOutageKeepsDirtyAndUncertainDoesNotRepeat(t *testing.T) {
	mem := &fakeMem{fail: errors.New("connection refused")}
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-decision-1", ComponentDecision, 1)
	in, out, think := int64(2), int64(0), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err == nil || len(mem.notes) != 0 {
		t.Fatalf("err=%v notes=%d", err, len(mem.notes))
	}
	mem.fail = nil
	if err := tr.Flush(context.Background()); err != nil || len(mem.notes) != 1 {
		t.Fatalf("retry err=%v notes=%d", err, len(mem.notes))
	}
	mem.uncertain = true
	lease, _ = tr.Begin("gemini-decision-1", ComponentDecision, 1)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err == nil {
		t.Fatal("expected uncertain flush")
	}
	writes := mem.writes
	mem.uncertain = false
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if mem.writes != writes {
		t.Fatalf("reconcile wrote again: %d -> %d", writes, mem.writes)
	}
	snap := tr.Snapshot()
	if snap.Models[0].Requests != 2 {
		t.Fatalf("requests = %d", snap.Models[0].Requests)
	}
}

func TestDayReset(t *testing.T) {
	now := time.Date(2026, 12, 6, 23, 0, 0, 0, time.UTC)
	tr := New(Config{Defaults: Limit{RPD: 1}, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, Actual{})
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1); err == nil {
		t.Fatal("rpd allowed a second request")
	}
	now = now.Add(2 * time.Hour)
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1); err != nil {
		t.Fatal(err)
	}
}

type fakeMem struct {
	mu        sync.Mutex
	notes     []Note
	fail      error
	uncertain bool
	writes    int
}

func (f *fakeMem) SearchUsage(context.Context, int) ([]Note, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]Note(nil), f.notes...)
	return out, true, nil
}

func (f *fakeMem) RememberUsage(_ context.Context, text, _ string, attrs string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if f.fail != nil {
		return f.fail
	}
	note := Note{Text: text, Attrs: parseAttrs(attrs)}
	if f.uncertain {
		f.notes = append(f.notes, note)
		return context.DeadlineExceeded
	}
	f.notes = append(f.notes, note)
	return nil
}

func parseAttrs(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range splitComma(raw) {
		k, v, ok := cut(part)
		if ok {
			out[k] = v
		}
	}
	return out
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func cut(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

func copyAttrs(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
