package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
)

func TestSummarizeCopiesEventUID(t *testing.T) {
	ev := sampleEvent("learn", "accepted-warning", "Warning", "BackOff", "accepted warning", 4, 1)
	ev.UID = "uid-accepted"
	ev.ResourceVersion = "42"
	s := Summarize("add", ev)
	if s.EventUID != "uid-accepted" {
		t.Fatalf("EventUID = %q", s.EventUID)
	}
	if s.ResourceVersion != "42" || s.Delivery != DeliveryEvent || s.Suppressed != 0 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestDedupSummaryReachesTheHandlerWithoutReplacingSeriesCount(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	handler := &recordHandler{}
	c, err := New(fake.NewSimpleClientset(), Options{
		Dedup:       true,
		DedupWindow: time.Minute,
		Clock:       clock,
		Warnings:    handler,
	}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	first := sampleEvent("learn", "accepted-warning", "Warning", "BackOff", "accepted warning", 1, 0)
	first.UID = "uid-accepted"
	first.ResourceVersion = "10"
	c.deliver("add", first)
	updated := first.DeepCopy()
	updated.ResourceVersion = "11"
	updated.Series.Count = 4
	c.deliver("update", updated)
	if handler.len() != 1 {
		t.Fatalf("callbacks inside the window were delivered: %d", handler.len())
	}
	clock.Advance(time.Minute)
	again := updated.DeepCopy()
	again.ResourceVersion = "12"
	c.deliver("update", again)
	got := handler.snapshot()
	if len(got) != 3 {
		t.Fatalf("deliveries = %d, want the summary and the next window: %+v", len(got), got)
	}
	if got[0].Delivery != DeliveryEvent || got[0].Count != 1 || got[0].Suppressed != 0 {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].Delivery != DeliverySummary || got[1].Count != 4 || got[1].Suppressed != 1 || got[1].ResourceVersion != "11" {
		t.Fatalf("summary = %+v", got[1])
	}
	if got[1].Count == int32(got[1].Suppressed) {
		t.Fatal("series count collapsed into the callback count")
	}
	if got[2].Delivery != DeliveryEvent || got[2].Count != 4 || got[2].Suppressed != 0 {
		t.Fatalf("next window = %+v", got[2])
	}
}

type recordHandler struct {
	mu  sync.Mutex
	got []Summary
}

func (h *recordHandler) HandleWarning(s Summary) {
	h.mu.Lock()
	h.got = append(h.got, s)
	h.mu.Unlock()
}

func (h *recordHandler) len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.got)
}

func (h *recordHandler) snapshot() []Summary {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Summary(nil), h.got...)
}

type countingHandler struct {
	n int
}

func (h *countingHandler) HandleWarning(Summary) { h.n++ }

func TestWarningHandlerSeesOneLoggedWarningWhenDedupSuppressesTheRepeat(t *testing.T) {
	handler := &countingHandler{}
	client := fake.NewSimpleClientset()
	c, err := New(client, Options{
		Dedup:       true,
		DedupWindow: time.Minute,
		Warnings:    handler,
	}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	ev := sampleEvent("learn", "accepted-warning", "Warning", "BackOff", "accepted warning", 1, 0)
	ev.UID = "uid-accepted"
	c.deliver("add", ev)
	c.deliver("update", ev)
	normal := sampleEvent("learn", "normal", "Normal", "Pulled", "pulled", 1, 0)
	c.deliver("add", normal)
	if handler.n != 1 {
		t.Fatalf("handler calls = %d, want 1", handler.n)
	}
}

func TestSummarizePrefersSeriesCountAndRegardingNote(t *testing.T) {
	ev := sampleEvent("learn", "accepted-warning", "Warning", "BackOff", "accepted warning", 4, 1)
	s := Summarize("add", ev)
	if s.Count != 4 {
		t.Fatalf("Count = %d, want Series.Count 4 rather than DeprecatedCount 1", s.Count)
	}
	if s.Message != "accepted warning" {
		t.Fatalf("Message = %q, want Event.Note", s.Message)
	}
	if s.InvolvedKind != "Pod" || s.InvolvedNamespace != "learn" || s.InvolvedName != "web-0" {
		t.Fatalf("Regarding = %s/%s/%s", s.InvolvedKind, s.InvolvedNamespace, s.InvolvedName)
	}
	if s.ReportingController != "alwayson-learn.test" {
		t.Fatalf("ReportingController = %q", s.ReportingController)
	}
}

func TestSummarizeFallsBackWhenSeriesIsAbsent(t *testing.T) {
	ev := sampleEvent("learn", "once", "Normal", "Started", "once", 0, 7)
	s := Summarize("add", ev)
	if s.Count != 7 {
		t.Fatalf("Count = %d, want DeprecatedCount 7", s.Count)
	}
}

func TestHandlersLogUpdateAndDelete(t *testing.T) {
	buf := &lockedBuffer{}
	c := newController(t, Options{}, buf)
	ev := sampleEvent("learn", "web-0.BackOff", "Warning", "BackOff", "restarting", 2, 0)

	c.onUpdate(nil, ev)
	c.onDelete(cache.DeletedFinalStateUnknown{Key: "learn/web-0.BackOff", Obj: ev})

	logs := decodeLogs(t, buf.String())
	if len(logs) != 2 {
		t.Fatalf("logs = %s", buf.String())
	}
	if logs[0]["op"] != "update" || logs[0]["level"] != "warn" || logs[0]["note"] != "restarting" {
		t.Fatalf("update log = %v", logs[0])
	}
	if logs[1]["op"] != "delete" || logs[1]["reason"] != "BackOff" || logs[1]["count"] != float64(2) {
		t.Fatalf("delete log = %v", logs[1])
	}
}

func TestSkipInfoFiltersNormalAddAndKeepsWarning(t *testing.T) {
	buf := &lockedBuffer{}
	c := newController(t, Options{SkipInfo: true}, buf)

	c.onAdd(sampleEvent("learn", "normal", "Normal", "Pulled", "filtered normal", 1, 0))
	c.onAdd(sampleEvent("learn", "warn", "Warning", "Failed", "accepted warning", 1, 0))

	got := buf.String()
	if strings.Contains(got, "filtered normal") || strings.Contains(got, "Pulled") {
		t.Fatalf("Normal add was logged with skip-info: %s", got)
	}
	logs := decodeLogs(t, got)
	if len(logs) != 1 || logs[0]["note"] != "accepted warning" || logs[0]["level"] != "warn" {
		t.Fatalf("logs = %s", got)
	}

	c.onUpdate(nil, sampleEvent("learn", "normal", "Normal", "Pulled", "normal update", 1, 0))
	logs = decodeLogs(t, buf.String())
	if len(logs) != 2 || logs[1]["op"] != "update" || logs[1]["level"] != "debug" || logs[1]["note"] != "normal update" {
		t.Fatalf("Normal update should stay at debug with skip-info: %s", buf.String())
	}
}

func TestFakeClientObservesWarningInNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(client, Options{Namespace: "learn", SkipInfo: true}, log)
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

	assertEventWatch(t, client, "learn")

	if _, err := client.EventsV1().Events("learn").Create(ctx, sampleEvent("learn", "filtered-normal", "Normal", "Pulled", "filtered normal", 1, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.EventsV1().Events("other").Create(ctx, sampleEvent("other", "other-ns", "Warning", "Failed", "other namespace", 1, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Events("learn").Create(ctx, &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{Name: "core-only", Namespace: "learn"},
		Reason:     "CoreOnly",
		Message:    "core v1 event",
		Type:       "Warning",
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods("learn").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "not-watched", Namespace: "learn"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	accepted := sampleEvent("learn", "accepted-warning", "Warning", "BackOff", "accepted warning", 4, 1)
	if _, err := client.EventsV1().Events("learn").Create(ctx, accepted, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	raw := waitFor(t, buf, "accepted warning")
	logs := decodeLogs(t, raw)
	var got map[string]any
	for _, line := range logs {
		if line["note"] == "accepted warning" {
			got = line
			break
		}
	}
	if got == nil {
		t.Fatalf("accepted warning missing: %s", raw)
	}
	if got["op"] != "add" || got["level"] != "warn" || got["type"] != "Warning" || got["reason"] != "BackOff" {
		t.Fatalf("accepted = %v", got)
	}
	if got["count"] != float64(4) {
		t.Fatalf("count = %v, want Series.Count 4", got["count"])
	}
	if got["involved.kind"] != "Pod" || got["involved.namespace"] != "learn" || got["involved.name"] != "web-0" {
		t.Fatalf("regarding = %v", got)
	}
	if got["event.namespace"] != "learn" || got["event.name"] != "accepted-warning" {
		t.Fatalf("event identity = %v", got)
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		raw = buf.String()
		for _, filtered := range []string{"filtered normal", "Pulled", "other namespace", "CoreOnly", "core v1 event", "not-watched"} {
			if strings.Contains(raw, filtered) {
				t.Fatalf("filtered event %q appeared in log: %s", filtered, raw)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertEventWatch(t, client, "learn")
}

func TestAllNamespacesWatchHasEmptyNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	buf := &lockedBuffer{}
	c := newStarted(t, client, Options{}, buf)
	_ = c
	assertEventWatch(t, client, "")
}

func TestRunReturnsAfterCancel(t *testing.T) {
	client := fake.NewSimpleClientset()
	buf := &lockedBuffer{}
	log := zerolog.New(buf).Level(zerolog.InfoLevel)
	c, err := New(client, Options{Namespace: "learn"}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Run(ctx)
	}()
	waitFor(t, buf, "event cache synced")
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if !strings.Contains(buf.String(), "shutdown requested") {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestIgnoreUnexpectedObject(t *testing.T) {
	buf := &lockedBuffer{}
	c := newController(t, Options{}, buf)
	c.onAdd("not-an-event")
	if !strings.Contains(buf.String(), "ignoring unexpected object") {
		t.Fatalf("log = %q", buf.String())
	}
}

func newController(t *testing.T, opts Options, buf *lockedBuffer) *Controller {
	t.Helper()
	c, err := New(fake.NewSimpleClientset(), opts, zerolog.New(buf).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newStarted(t *testing.T, client *fake.Clientset, opts Options, buf *lockedBuffer) *Controller {
	t.Helper()
	log := zerolog.New(buf).Level(zerolog.DebugLevel)
	c, err := New(client, opts, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		c.Shutdown()
	})
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return c
}

func assertEventWatch(t *testing.T, client *fake.Clientset, namespace string) {
	t.Helper()
	want := schema.GroupVersionResource{Group: "events.k8s.io", Version: "v1", Resource: "events"}
	var lists, watches int
	for _, action := range client.Actions() {
		verb := action.GetVerb()
		if verb != "list" && verb != "watch" {
			continue
		}
		got := action.GetResource()
		if got != want {
			t.Fatalf("%s resource = %s, want %s", verb, got, want)
		}
		if action.GetNamespace() != namespace {
			t.Fatalf("%s namespace = %q, want %q", verb, action.GetNamespace(), namespace)
		}
		switch verb {
		case "list":
			lists++
		case "watch":
			watches++
		}
	}
	if lists == 0 || watches == 0 {
		t.Fatalf("list=%d watch=%d, want a list and a watch for events.k8s.io/v1", lists, watches)
	}
}

func sampleEvent(namespace, name, typ, reason, note string, series, deprecated int32) *eventsv1.Event {
	ev := &eventsv1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		EventTime:           metav1.NowMicro(),
		ReportingController: "alwayson-learn.test",
		ReportingInstance:   "test",
		Action:              "Observe",
		Reason:              reason,
		Note:                note,
		Type:                typ,
		Regarding: corev1.ObjectReference{
			Kind:      "Pod",
			Namespace: namespace,
			Name:      "web-0",
		},
		DeprecatedCount: deprecated,
	}
	if series > 0 {
		ev.Series = &eventsv1.EventSeries{Count: series, LastObservedTime: ev.EventTime}
	}
	return ev
}

func waitFor(t *testing.T, buf *lockedBuffer, needle string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := buf.String()
		if strings.Contains(got, needle) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; log=%s", needle, buf.String())
	return ""
}

func decodeLogs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var logs []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		logs = append(logs, rec)
	}
	return logs
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *lockedBuffer) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Reset()
}
