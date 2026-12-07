package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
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
	if len(mem.notes) != 1 || mem.notes[0].Attrs["usage_version"] != "2" {
		t.Fatalf("notes = %+v", mem.notes)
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

func TestDefaultLimitAndOverrides(t *testing.T) {
	defaults, perModel, err := ParseLimits(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultLimit()
	if defaults != want || len(perModel) != 0 {
		t.Fatalf("defaults=%+v models=%v", defaults, perModel)
	}
	defaults, perModel, err = ParseLimits([]string{
		"default=rpm:0,rph:0,rpd:0,tpm:0,tph:0,tpd:0,vpd:0,cpd:0",
		"gemini-3.8-flash=rpd:1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if defaults != (Limit{}) {
		t.Fatalf("learning profile = %+v", defaults)
	}
	got := perModel["gemini-3.8-flash"]
	if got.RPD != 1 || got.RPM != 0 || got.TPD != 0 {
		t.Fatalf("overlay = %+v", got)
	}
	defaults, perModel, err = ParseLimits([]string{"gemini-decision-1=rpm:3"})
	if err != nil {
		t.Fatal(err)
	}
	got = perModel["gemini-decision-1"]
	if defaults.RPM != 20 || defaults.RPH != 200 || defaults.TPD != 2_000_000 || defaults.VoiceMin != 30 || defaults.CostPerDay != 0 || got.RPM != 3 || got.RPH != 200 || got.TPD != 2_000_000 {
		t.Fatalf("defaults=%+v model=%+v", defaults, got)
	}
}

func TestHourlyWindowResetsAndTokenCapIsSettled(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 10, 0, 0, time.UTC)
	tr := New(Config{Defaults: Limit{RPH: 2, TPH: 5, TPD: 9, RPM: 0, RPD: 0, TPM: 0}, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	finish := func(in, out int64) {
		t.Helper()
		lease, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
		if err != nil {
			t.Fatal(err)
		}
		tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: new(int64)})
	}
	finish(1, 1)
	finish(1, 1)
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1); err == nil {
		t.Fatal("third request was inside the hour cap")
	}
	now = now.Add(time.Hour)
	finish(3, 3)
	if _, err := tr.Begin("gemini-3.8-flash", ComponentChat, 1); err == nil {
		t.Fatal("settled tokens did not hit tph")
	}
	snap := tr.Snapshot()
	if snap.Models[0].Caps["tph"].Limit != 5 || snap.Models[0].Requests != 3 {
		t.Fatalf("snapshot = %+v", snap.Models[0])
	}
}

func TestBlockedBeginCountsNoRequest(t *testing.T) {
	now := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	tr := New(Config{Defaults: Limit{RPD: 1}, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3.8-flash", ComponentReflection, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr.Release(lease)
	lease, err = tr.Begin("gemini-3.8-flash", ComponentReflection, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, Actual{})
	if _, err := tr.Begin("gemini-3.8-flash", ComponentReflection, 1); err == nil {
		t.Fatal("second request passed rpd")
	}
	if tr.Snapshot().Models[0].Requests != 1 {
		t.Fatalf("requests = %d", tr.Snapshot().Models[0].Requests)
	}
}

func TestUnchangedFlushWritesNothing(t *testing.T) {
	mem := &fakeMem{}
	tr := New(Config{Namespace: "ns", Workspace: "ws", Memory: mem, Log: zerolog.Nop()})
	if err := tr.Flush(context.Background()); err != nil || mem.writes != 0 {
		t.Fatalf("err=%v writes=%d", err, mem.writes)
	}
}

func TestForgetFailureLeavesTheDuplicate(t *testing.T) {
	mem := &fakeMem{}
	now := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Writer: "p1", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	in, out, think := int64(1), int64(1), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil || len(mem.notes) != 1 {
		t.Fatalf("first err=%v notes=%d", err, len(mem.notes))
	}
	mem.forgetErr = errors.New("forget refused")
	lease, _ = tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err == nil || len(mem.notes) != 2 {
		t.Fatalf("err=%v notes=%d", err, len(mem.notes))
	}
	snap := tr.Snapshot()
	if snap.Models[0].Persist != "cleanup-pending" || snap.Models[0].Requests != 2 || snap.FlushError == "" {
		t.Fatalf("snapshot persist=%s err=%s requests=%d", snap.Models[0].Persist, snap.FlushError, snap.Models[0].Requests)
	}
}

func TestIncompleteLookupDeletesNothing(t *testing.T) {
	mem := &fakeMem{}
	now := time.Date(2026, 12, 6, 7, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Writer: "p1", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	in, out, think := int64(1), int64(0), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	mem.incomplete = true
	err := tr.Flush(context.Background())
	if err == nil || mem.writes != 0 || mem.forgets != 0 {
		t.Fatalf("err=%v writes=%d forgets=%d", err, mem.writes, mem.forgets)
	}
	if !strings.Contains(err.Error(), "truncated") {
		t.Fatal(err)
	}
}

func TestUnrelatedNotesAndCountsStay(t *testing.T) {
	mem := &fakeMem{notes: []Note{{
		QN: "session//memory/other", Text: "leave me", Attrs: map[string]string{"type": "issue", "usage_key": "other"},
	}}}
	now := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Writer: "p1", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-decision-1", ComponentDecision, 1)
	in, out, think := int64(4), int64(1), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	lease, _ = tr.Begin("gemini-decision-1", ComponentDecision, 1)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	if err := tr.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mem.notes) != 2 {
		t.Fatalf("notes = %+v", mem.notes)
	}
	kept := false
	for _, note := range mem.notes {
		if note.QN == "session//memory/other" && note.Text == "leave me" {
			kept = true
		}
	}
	if !kept || tr.Snapshot().Models[0].Requests != 2 || tr.Snapshot().Models[0].Input != 8 {
		t.Fatalf("kept=%v snap=%+v", kept, tr.Snapshot().Models[0])
	}
}

func TestConcurrentFlushKeepsOneNote(t *testing.T) {
	mem := &fakeMem{}
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	tr := New(Config{Namespace: "ns", Workspace: "ws", Writer: "p1", Memory: mem, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, _ := tr.Begin("gemini-3.8-flash", ComponentChat, 1)
	in, out, think := int64(2), int64(2), int64(0)
	tr.Finish(lease, Actual{Input: &in, Output: &out, Thinking: &think})
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errCh <- tr.Flush(context.Background())
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(mem.notes) != 1 || mem.notes[0].Attrs["usage_version"] != "1" {
		t.Fatalf("notes = %+v", mem.notes)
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
	mu          sync.Mutex
	notes       []Note
	fail        error
	forgetErr   error
	uncertain   bool
	incomplete  bool
	writes      int
	forgets     int
	forgottenQN []string
}

func (f *fakeMem) SearchUsage(_ context.Context, attr string, limit int) (Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var notes []Note
	for _, n := range f.notes {
		if attrMatch(n, attr) {
			notes = append(notes, n)
		}
	}
	selected := len(notes)
	if limit > 0 && len(notes) > limit {
		notes = notes[:limit]
	}
	if f.incomplete {
		if len(notes) > 1 {
			notes = notes[:1]
		}
		return Page{Notes: notes, Selected: selected + 5, Returned: len(notes), SelectedKnown: true}, nil
	}
	return Page{Notes: notes, Selected: selected, Returned: len(notes), SelectedKnown: true}, nil
}

func (f *fakeMem) RememberUsage(_ context.Context, text, _ string, attrs string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if f.fail != nil {
		return "", f.fail
	}
	qn := "session//memory/usage-" + strconv.Itoa(f.writes)
	note := Note{QN: qn, Text: text, Attrs: parseAttrs(attrs)}
	f.notes = append(f.notes, note)
	if f.uncertain {
		return qn, context.DeadlineExceeded
	}
	return qn, nil
}

func (f *fakeMem) ForgetUsage(_ context.Context, qn, usageKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgets++
	f.forgottenQN = append(f.forgottenQN, qn)
	if f.forgetErr != nil {
		return f.forgetErr
	}
	for i, n := range f.notes {
		if n.QN != qn {
			continue
		}
		if n.Attrs["type"] != "usage" || n.Attrs["usage_key"] != usageKey {
			return errors.New("refusing to forget a note that is not this usage key")
		}
		f.notes = append(f.notes[:i], f.notes[i+1:]...)
		return nil
	}
	return errors.New("usage note is missing")
}

func attrMatch(note Note, attr string) bool {
	k, v, ok := strings.Cut(attr, "=")
	if !ok {
		return false
	}
	return note.Attrs[k] == v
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
