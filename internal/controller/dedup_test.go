package controller

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

var errListUnavailable = errors.New("event list unavailable")

type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func newManualClock(now time.Time) *manualClock {
	return &manualClock{now: now}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newDedupController(t *testing.T, buf *lockedBuffer, opts Options) *Controller {
	t.Helper()
	opts.Dedup = true
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(fake.NewSimpleClientset(), opts, log)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func repeatWarning(name, note string, series int32) *eventsv1.Event {
	return sampleEvent("learn", name, "Warning", "BackOff", note, series, 0)
}

func summariesOf(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range decodeLogs(t, raw) {
		if line["message"] == "event repeats" {
			out = append(out, line)
		}
	}
	return out
}

func numField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return -1
	}
}

func TestDedupSuppressesDuplicateAndKeepsDistinctEvent(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute})

	first := repeatWarning("backoff-a", "same backoff", 1)
	c.onAdd(first)
	again := first.DeepCopy()
	again.Name = "backoff-b"
	again.Series.Count = 4
	c.onUpdate(nil, again)

	other := repeatWarning("failed-web-1", "other pod failed", 1)
	other.Reason = "Failed"
	other.Regarding.Name = "web-1"
	c.onAdd(other)

	lines := decodeLogs(t, buf.String())
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want the first backoff and the distinct pod; log=%s", len(lines), buf.String())
	}
	if lines[0]["note"] != "same backoff" || numField(lines[0], "count") != 1 {
		t.Fatalf("first = %v", lines[0])
	}
	if lines[1]["note"] != "other pod failed" || lines[1]["involved.name"] != "web-1" || lines[1]["reason"] != "Failed" {
		t.Fatalf("distinct = %v", lines[1])
	}
	if len(summariesOf(t, buf.String())) != 0 {
		t.Fatalf("summary before the window expired: %s", buf.String())
	}
	if c.deduper.len() != 2 {
		t.Fatalf("keys = %d, want both the suppressed backoff and the distinct pod", c.deduper.len())
	}
}

func TestDedupKeyIgnoresEventNameAndUsesReportingController(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute})

	kubelet := repeatWarning("one", "back-off", 1)
	kubelet.ReportingController = "kubelet"
	c.onAdd(kubelet)

	renamed := kubelet.DeepCopy()
	renamed.Name = "two"
	renamed.Series.Count = 2
	c.onAdd(renamed)

	otherController := kubelet.DeepCopy()
	otherController.Name = "three"
	otherController.ReportingController = "job-controller"
	c.onAdd(otherController)

	lines := decodeLogs(t, buf.String())
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want kubelet once and job-controller once; log=%s", len(lines), buf.String())
	}
	if lines[0]["reportingController"] != "kubelet" || lines[1]["reportingController"] != "job-controller" {
		t.Fatalf("controllers = %v and %v", lines[0]["reportingController"], lines[1]["reportingController"])
	}
}

func TestDedupExpiryBoundarySeparatesCountFromRepeats(t *testing.T) {
	start := time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)
	clock := newManualClock(start)
	buf := &lockedBuffer{}
	window := 5 * time.Minute
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: window})

	c.onAdd(repeatWarning("backoff", "back-off", 1))
	clock.Advance(window - time.Nanosecond)
	inside := repeatWarning("backoff", "back-off", 3)
	c.onUpdate(nil, inside)
	if got := summariesOf(t, buf.String()); len(got) != 0 {
		t.Fatalf("summary inside the window: %v", got)
	}
	if len(decodeLogs(t, buf.String())) != 1 || numField(decodeLogs(t, buf.String())[0], "count") != 1 {
		t.Fatalf("repeat was logged: %s", buf.String())
	}

	clock.Advance(time.Nanosecond)
	c.emitAll(c.deduper.sweep())
	lines := summariesOf(t, buf.String())
	if len(lines) != 1 {
		t.Fatalf("summaries = %d, log=%s", len(lines), buf.String())
	}
	if lines[0]["flush"] != flushExpiry || numField(lines[0], "repeats") != 1 || numField(lines[0], "count") != 3 {
		t.Fatalf("summary = %v, want flush=expiry repeats=1 count=3", lines[0])
	}

	buf.Reset()
	c.emitAll(c.deduper.flush())
	if got := summariesOf(t, buf.String()); len(got) != 0 {
		t.Fatalf("shutdown repeated the expiry summary: %v", got)
	}
}

func TestDedupArrivalAfterExpiryOpensNewWindow(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute})
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 2))
	buf.Reset()
	clock.Advance(5 * time.Minute)
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 8))

	lines := decodeLogs(t, buf.String())
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want expiry summary then a new first line; log=%s", len(lines), buf.String())
	}
	if lines[0]["flush"] != flushExpiry || numField(lines[0], "repeats") != 1 || numField(lines[0], "count") != 2 {
		t.Fatalf("summary = %v", lines[0])
	}
	if lines[1]["message"] == "event repeats" || numField(lines[1], "count") != 8 {
		t.Fatalf("new first = %v", lines[1])
	}
}

func TestDedupDisabledLogsEveryUpdate(t *testing.T) {
	buf := &lockedBuffer{}
	c := newController(t, Options{Dedup: false}, buf)
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 2))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 3))
	lines := decodeLogs(t, buf.String())
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3; log=%s", len(lines), buf.String())
	}
	for i, want := range []int{1, 2, 3} {
		if numField(lines[i], "count") != want || lines[i]["message"] == "event repeats" {
			t.Fatalf("line %d = %v", i, lines[i])
		}
	}
	if c.deduper != nil {
		t.Fatal("disabled dedup built a ledger")
	}
}

func TestDedupZeroWindowAndCapUseDefaults(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	d := newDeduper(clock, 0, 0)
	if d.window != 5*time.Minute || d.maxKeys != 10000 {
		t.Fatalf("zero bounds = %s %d", d.window, d.maxKeys)
	}
	negative := newDeduper(clock, -time.Second, -3)
	if negative.window != 5*time.Minute || negative.maxKeys != 10000 {
		t.Fatalf("negative bounds = %s %d", negative.window, negative.maxKeys)
	}

	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock})
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	clock.Advance(5*time.Minute - time.Nanosecond)
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 2))
	if len(decodeLogs(t, buf.String())) != 1 {
		t.Fatalf("default window did not suppress: %s", buf.String())
	}
	clock.Advance(time.Nanosecond)
	c.emitAll(c.deduper.sweep())
	got := summariesOf(t, buf.String())
	if len(got) != 1 || got[0]["flush"] != flushExpiry {
		t.Fatalf("default expiry = %v", got)
	}
}

func TestDedupEvictionFlushesOldestKeyOnce(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute, DedupMaxKeys: 1})

	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 6))
	other := repeatWarning("other", "other pod", 1)
	other.Regarding.Name = "web-1"
	c.onAdd(other)

	lines := summariesOf(t, buf.String())
	if len(lines) != 1 || lines[0]["flush"] != flushEviction || numField(lines[0], "repeats") != 1 || numField(lines[0], "count") != 6 {
		t.Fatalf("eviction = %v", lines)
	}
	if lines[0]["involved.name"] != "web-0" {
		t.Fatalf("evicted key = %v", lines[0])
	}
	if c.deduper.len() != 1 {
		t.Fatalf("keys = %d, want the new key only", c.deduper.len())
	}
	buf.Reset()
	c.emitAll(c.deduper.flush())
	if got := summariesOf(t, buf.String()); len(got) != 0 {
		t.Fatalf("shutdown repeated the eviction summary: %v", got)
	}
}

func TestDedupDeleteFlushesThenLogsDelete(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute})
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 3))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 7))
	buf.Reset()
	c.onDelete(repeatWarning("backoff", "back-off", 7))

	lines := decodeLogs(t, buf.String())
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want summary then delete; log=%s", len(lines), buf.String())
	}
	if lines[0]["flush"] != flushDelete || numField(lines[0], "repeats") != 2 || numField(lines[0], "count") != 7 {
		t.Fatalf("summary = %v", lines[0])
	}
	if lines[1]["op"] != "delete" || lines[1]["message"] == "event repeats" {
		t.Fatalf("delete = %v", lines[1])
	}
	buf.Reset()
	c.emitAll(c.deduper.flush())
	if got := buf.String(); got != "" {
		t.Fatalf("shutdown repeated the delete summary: %s", got)
	}
}

func TestDedupSkipInfoIsNotTracked(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	buf := &lockedBuffer{}
	c := newDedupController(t, buf, Options{Clock: clock, DedupWindow: 5 * time.Minute, SkipInfo: true})
	normal := sampleEvent("learn", "pulled", "Normal", "Pulled", "filtered normal", 1, 0)
	c.onAdd(normal)
	c.onAdd(normal)
	if c.deduper.len() != 0 {
		t.Fatalf("skipped normal adds were tracked, keys=%d", c.deduper.len())
	}
	clock.Advance(5 * time.Minute)
	c.emitAll(c.deduper.sweep())
	if buf.String() != "" {
		t.Fatalf("skipped normal produced a log: %s", buf.String())
	}
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	if c.deduper.len() != 1 {
		t.Fatalf("warning keys = %d", c.deduper.len())
	}
}

func TestDedupConcurrentObserveAndSweep(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC))
	d := newDeduper(clock, time.Minute, 100)
	const goroutines = 8
	const each = 100
	shared := Summarize("update", repeatWarning("shared", "back-off", 1))
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < each; j++ {
				d.observe(shared)
			}
		}()
		go func(i int) {
			defer wg.Done()
			ev := repeatWarning("pod", "distinct", 1)
			ev.Regarding.Name = "web-" + string(rune('a'+i))
			own := Summarize("add", ev)
			for j := 0; j < each; j++ {
				d.observe(own)
				d.sweep()
			}
		}(i)
	}
	wg.Wait()
	if d.len() != goroutines+1 {
		t.Fatalf("keys = %d, want %d", d.len(), goroutines+1)
	}
	recs := d.flush()
	var sharedRec *logRecord
	for i := range recs {
		if recs[i].summary.Message == "back-off" {
			sharedRec = &recs[i]
		}
		if recs[i].flush != flushShutdown {
			t.Fatalf("flush reason = %s", recs[i].flush)
		}
	}
	if sharedRec == nil || sharedRec.repeats != goroutines*each-1 {
		t.Fatalf("shared summary = %+v, want repeats %d", sharedRec, goroutines*each-1)
	}
	if d.len() != 0 {
		t.Fatalf("keys after flush = %d", d.len())
	}
	if again := d.observe(shared); len(again) != 1 || again[0].kind != recordEvent || d.len() != 0 {
		t.Fatalf("sealed observe mutated the ledger: %+v len=%d", again, d.len())
	}
}

func TestDedupShutdownFlushWaitsForSweep(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	hook := func() {
		once.Do(func() {
			close(started)
			<-release
		})
	}
	beforeSweepHook.Store(&hook)
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		beforeSweepHook.Store(nil)
	})

	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(fake.NewSimpleClientset(), Options{
		Dedup:       true,
		DedupWindow: 5 * time.Minute,
	}, log)
	if err != nil {
		t.Fatal(err)
	}
	c.sweepInterval = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- c.Run(ctx) }()
	waitFor(t, buf, "event cache synced")
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 5))

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("sweep did not start")
	}
	cancel()
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-errCh:
		t.Fatalf("Run returned while sweep was blocked: %v; log=%s", err, buf.String())
	default:
	}
	if strings.Contains(buf.String(), "event repeats") {
		t.Fatalf("summary flushed before sweep returned: %s", buf.String())
	}
	close(release)

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after sweep unblocked")
	}
	got := summariesOf(t, buf.String())
	if len(got) != 1 || got[0]["flush"] != flushShutdown || numField(got[0], "repeats") != 1 || numField(got[0], "count") != 5 {
		t.Fatalf("summaries = %v", got)
	}
	if c.deduper.len() != 0 {
		t.Fatalf("keys after shutdown = %d", c.deduper.len())
	}
}

func TestDedupFinalFlushWaitsForInformerCallback(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var calls atomic.Int32
	hook := func(Summary) {
		if calls.Add(1) == 2 {
			close(started)
			<-release
		}
	}
	beforeDedupHook.Store(&hook)
	t.Cleanup(func() {
		beforeDedupHook.Store(nil)
		select {
		case <-release:
		default:
			close(release)
		}
	})

	client := fake.NewSimpleClientset()
	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(client, Options{Namespace: "learn", Dedup: true, DedupWindow: 5 * time.Minute, SkipInfo: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- c.Run(ctx) }()
	waitFor(t, buf, "event cache synced")

	created, err := client.EventsV1().Events("learn").Create(context.Background(), repeatWarning("backoff", "back-off", 1), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	updated := created.DeepCopy()
	updated.Series.Count = 4
	updateErr := make(chan error, 1)
	go func() {
		_, err := client.EventsV1().Events("learn").Update(context.Background(), updated, metav1.UpdateOptions{})
		updateErr <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("second callback did not block")
	}
	cancel()
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-errCh:
		t.Fatalf("Run returned while an informer callback was blocked: %v; log=%s", err, buf.String())
	default:
	}
	if strings.Contains(buf.String(), "event repeats") {
		t.Fatalf("summary flushed before the callback returned: %s", buf.String())
	}
	close(release)

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the callback unblocked")
	}
	select {
	case err := <-updateErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("update did not return")
	}
	got := summariesOf(t, buf.String())
	if len(got) != 1 || got[0]["flush"] != flushShutdown || numField(got[0], "repeats") != 1 || numField(got[0], "count") != 4 {
		t.Fatalf("summaries = %v; log=%s", got, buf.String())
	}
	if c.deduper.len() != 0 {
		t.Fatalf("keys after final flush = %d", c.deduper.len())
	}
	c.onAdd(repeatWarning("backoff", "back-off", 9))
	if c.deduper.len() != 0 || len(summariesOf(t, buf.String())) != 1 {
		t.Fatalf("late callback mutated the ledger or added a summary: keys=%d log=%s", c.deduper.len(), buf.String())
	}
}

func TestDedupSyncFailureFlushesOnceAndSeals(t *testing.T) {
	// A list error keeps HasSynced false, so a cancelled context fails Start.
	// client-go abandons an in-flight list on cancellation and does not deliver
	// that list, so the failure path is the same finish as a clean shutdown:
	// wait for the informer and the sweep, then flush and seal once.
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "events", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errListUnavailable
	})
	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(client, Options{Dedup: true, DedupWindow: 5 * time.Minute}, log)
	if err != nil {
		t.Fatal(err)
	}
	c.onAdd(repeatWarning("backoff", "back-off", 1))
	c.onUpdate(nil, repeatWarning("backoff", "back-off", 4))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- c.Run(ctx) }()
	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "did not sync") {
			t.Fatalf("Run error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run hung after the cache failed to sync")
	}
	got := summariesOf(t, buf.String())
	if len(got) != 1 || got[0]["flush"] != flushShutdown || numField(got[0], "repeats") != 1 || numField(got[0], "count") != 4 {
		t.Fatalf("summaries = %v; log=%s", got, buf.String())
	}
	if strings.Contains(buf.String(), "shutdown requested") {
		t.Fatalf("sync failure was reported as a clean shutdown: %s", buf.String())
	}
	c.Shutdown()
	c.onAdd(repeatWarning("later", "after seal", 1))
	if c.deduper.len() != 0 || len(summariesOf(t, buf.String())) != 1 {
		t.Fatalf("post-flush observe changed the ledger: keys=%d log=%s", c.deduper.len(), buf.String())
	}
}

func TestDedupInitialListCollapsesSameKey(t *testing.T) {
	sameA := repeatWarning("backoff-a", "same backoff", 1)
	sameB := repeatWarning("backoff-b", "same backoff", 2)
	other := repeatWarning("failed", "other pod failed", 1)
	other.Reason = "Failed"
	other.Regarding.Name = "web-1"
	normal := sampleEvent("learn", "pulled", "Normal", "Pulled", "filtered normal", 1, 0)
	elsewhere := repeatWarning("other-ns", "other namespace", 1)
	elsewhere.Namespace = "other"
	elsewhere.Regarding.Namespace = "other"

	client := fake.NewSimpleClientset(sameA, sameB, other, normal, elsewhere)
	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(client, Options{Namespace: "learn", Dedup: true, SkipInfo: true, DedupWindow: 5 * time.Minute}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		c.Shutdown()
	}()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, buf, "other pod failed")
	raw := buf.String()
	if strings.Contains(raw, "filtered normal") || strings.Contains(raw, "other namespace") {
		t.Fatalf("filtered event was logged: %s", raw)
	}
	var same, distinct int
	for _, line := range decodeLogs(t, raw) {
		switch line["note"] {
		case "same backoff":
			same++
		case "other pod failed":
			distinct++
		}
	}
	if same != 1 || distinct != 1 {
		t.Fatalf("same=%d distinct=%d, log=%s", same, distinct, raw)
	}
	if c.deduper.len() != 2 {
		t.Fatalf("keys = %d, want the collapsed backoff and the distinct pod", c.deduper.len())
	}
}
