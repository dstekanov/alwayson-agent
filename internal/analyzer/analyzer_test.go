package analyzer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func TestThresholdsOpenOnlyAtTheDocumentedBounds(t *testing.T) {
	cases := []struct {
		blast   string
		wantSev issue.Severity
		open    bool
	}{
		{blast: "0.199", open: false},
		{blast: "0.2", wantSev: issue.Warning, open: true},
		{blast: "0.499", wantSev: issue.Warning, open: true},
		{blast: "0.5", wantSev: issue.Critical, open: true},
	}
	for _, tc := range cases {
		t.Run(tc.blast, func(t *testing.T) {
			caller := newFake()
			caller.services["web-0"] = serviceNode("web-0", tc.blast)
			a, buf := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
			a.ingest(context.Background(), warn("uid-"+tc.blast, "web-0", "LearnHigh", "note", "1", 1))
			got := a.Store().List()
			if tc.open {
				if len(got) != 1 || got[0].Severity != tc.wantSev || got[0].StartingSeverity != tc.wantSev {
					t.Fatalf("issues = %+v", got)
				}
				return
			}
			if len(got) != 0 {
				t.Fatalf("blast %s opened %+v", tc.blast, got)
			}
			if !containsMessage(buf, "remembered event, blast below warning threshold") {
				t.Fatalf("log = %s", buf.String())
			}
		})
	}
}

func TestKnownServiceMemoryFailureStillOpensAndDoesNotRetry(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	caller.rememberErr = errors.New("connection reset")
	a, buf := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	s := warn("uid-1", "web-0", "LearnHigh", "back-off", "10", 1)
	a.ingest(context.Background(), s)
	a.ingest(context.Background(), s)
	got := a.Store().List()
	if len(got) != 1 || got[0].ID != "iss-1" || got[0].Severity != issue.Warning {
		t.Fatalf("issues = %+v", got)
	}
	if got[0].Memory != issue.MemoryDegraded || got[0].Events[0].FactMemory != issue.MemoryDegraded {
		t.Fatalf("memory = %+v", got[0])
	}
	if caller.count(xrayToolRemember) != 2 {
		t.Fatalf("remember calls = %d, want the fact and the issue note", caller.count(xrayToolRemember))
	}
	a.ingest(context.Background(), s)
	if caller.count(xrayToolRemember) != 2 {
		t.Fatalf("uncertain write was retried: %d", caller.count(xrayToolRemember))
	}
	if containsMessage(buf, "observed fact stored") || containsMessage(buf, "issue note stored") {
		t.Fatalf("log claims a note was stored:\n%s", buf.String())
	}
	if !containsMessage(buf, "observed fact was not stored") || !containsMessage(buf, "issue opened; fact note was not stored") {
		t.Fatalf("log = %s", buf.String())
	}
	for _, note := range caller.saved() {
		if strings.Contains(note.text, "is in the session map") || strings.Contains(strings.ToLower(note.text+" "+note.attrs), "blast") {
			t.Fatalf("note claims persistence or blast: %+v", note)
		}
	}
	if len(caller.saved()) != 0 {
		t.Fatalf("failed writes were kept as notes: %+v", caller.saved())
	}
}

func TestAttemptedWriteStateDoesNotEvictAFailure(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	caller.services["web"] = serviceNode("web", "0.4")
	caller.rememberErr = errors.New("connection reset")
	a, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 1)
	a.ingest(context.Background(), warn("uid-a", "web-0", "LearnHigh", "one", "1", 1))
	before := caller.count(xrayToolRemember)
	a.ingest(context.Background(), warn("uid-b", "web", "LearnHigh", "two", "1", 1))
	if caller.count(xrayToolRemember) != before {
		t.Fatalf("full failure state still wrote: before=%d after=%d", before, caller.count(xrayToolRemember))
	}
	got := a.Store().List()
	if len(got) != 2 {
		t.Fatalf("issues = %d, want both verified incidents", len(got))
	}
	for _, iss := range got {
		if iss.Memory == issue.MemoryStored {
			t.Fatalf("full state claimed stored: %+v", iss)
		}
	}
}

func TestDuplicateUpdateDoesNotRegressOrInflate(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	a, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	a.ingest(context.Background(), warn("uid-1", "web-0", "LearnHigh", "note", "10", 1))
	raised := warn("uid-1", "web-0", "LearnHigh", "note", "2", 4)
	raised.Delivery = controller.DeliverySummary
	raised.Suppressed = 3
	a.ingest(context.Background(), raised)
	dup := raised
	dup.ResourceVersion = "999"
	dup.Delivery = controller.DeliveryEvent
	dup.Suppressed = 9
	a.ingest(context.Background(), dup)
	stale := warn("uid-1", "web-0", "LearnHigh", "note", "1000", 2)
	a.ingest(context.Background(), stale)
	got, ok := a.Store().Get("iss-1")
	if !ok || len(got.Events) != 2 {
		t.Fatalf("occurrences = %+v", got.Events)
	}
	if got.Events[0].Count != 1 || got.Events[0].ResourceVersion != "10" || got.Events[1].Count != 4 || got.Events[1].ResourceVersion != "2" {
		t.Fatalf("refs = %+v", got.Events)
	}
	rows := a.events.List()
	if len(rows) != 1 || rows[0].SeriesCount != 4 || rows[0].SuppressedCallbacks != 3 {
		t.Fatalf("event row = %+v", rows)
	}
	if rows[0].SeriesCount == int32(rows[0].SuppressedCallbacks) || len(got.Events) == int(rows[0].SeriesCount) {
		t.Fatal("series count, suppressed callbacks, and occurrences were collapsed")
	}
	facts := 0
	for _, note := range caller.saved() {
		if note.attrsMap["type"] == "event" && note.attrsMap["evidence"] == "uid-1" {
			facts++
		}
	}
	if facts != 1 {
		t.Fatalf("fact notes = %d", facts)
	}
}

func TestDistinctEvidenceAppendsAndADifferentNoteStaysOneIncident(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	a, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	a.ingest(context.Background(), warn("uid-1", "web-0", "LearnHigh", "first note", "1", 1))
	a.ingest(context.Background(), warn("uid-2", "web-0", "LearnHigh", "second note", "1", 1))
	other := warn("uid-3", "web-0", "LearnOther", "first note", "1", 1)
	a.ingest(context.Background(), other)
	got := a.Store().List()
	if len(got) != 2 {
		t.Fatalf("issues = %d", len(got))
	}
	var grouped issue.Issue
	for _, iss := range got {
		if iss.Key.Reason == "LearnHigh" {
			grouped = iss
		}
	}
	if len(grouped.Events) != 2 || grouped.Events[0].EventUID != "uid-1" || grouped.Events[1].EventUID != "uid-2" {
		t.Fatalf("grouped = %+v", grouped)
	}
}

func TestUnknownServiceAndUnknownBlastDoNotOpen(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "NaN")
	a, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	a.ingest(context.Background(), warn("uid-miss", "missing-0", "LearnHigh", "note", "1", 1))
	a.ingest(context.Background(), warn("uid-nan", "web-0", "LearnHigh", "note", "1", 1))
	if len(a.Store().List()) != 0 {
		t.Fatalf("issues = %+v", a.Store().List())
	}
	rows := a.events.List()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	outcomes := map[string]string{}
	for _, row := range rows {
		outcomes[row.UID] = row.Outcome
	}
	if outcomes["uid-miss"] != "unknown_service" || outcomes["uid-nan"] != "unknown_blast" {
		t.Fatalf("outcomes = %+v", outcomes)
	}
	svcs := a.services.List()
	if len(svcs) != 1 || svcs[0].Name != "web-0" || svcs[0].BlastKnown {
		t.Fatalf("services = %+v", svcs)
	}
	for _, note := range caller.saved() {
		if strings.Contains(note.attrs, "blast") || strings.Contains(note.text, "low impact") {
			t.Fatalf("fabricated impact: %+v", note)
		}
	}
}

func TestRestartWritesADistinctIssueReference(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	first, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	second, _ := testAnalyzer(t, caller, "proc-b", 0.2, 0.5, 0)
	s := warn("uid-1", "web-0", "LearnHigh", "note", "1", 1)
	first.ingest(context.Background(), s)
	second.ingest(context.Background(), s)
	refs := map[string]int{}
	facts := 0
	for _, note := range caller.saved() {
		if note.attrsMap["type"] == "event" {
			facts++
			if note.attrsMap["workspace"] != "kind-alwayson-learn" || note.attrsMap["cluster"] != "https://127.0.0.1:62961" || note.attrsMap["evidence"] != "uid-1" {
				t.Fatalf("fact scope = %+v", note.attrsMap)
			}
		}
		if note.attrsMap["type"] == "issue" {
			refs[note.attrsMap["issue_ref"]]++
			if note.attrsMap["issue_id"] != "iss-1" {
				t.Fatalf("human id = %+v", note.attrsMap)
			}
		}
	}
	if facts != 1 {
		t.Fatalf("fact notes = %d", facts)
	}
	if refs["proc-a/iss-1"] != 1 || refs["proc-b/iss-1"] != 1 {
		t.Fatalf("issue refs = %+v", refs)
	}
}

func TestUnavailableLookupAndEmptyUIDDegradeWithoutAWrite(t *testing.T) {
	down := newFake()
	down.connected = false
	a, _ := testAnalyzer(t, down, "proc-a", 0.2, 0.5, 0)
	a.ingest(context.Background(), warn("uid-down", "web-0", "LearnHigh", "note", "1", 1))
	if len(a.Store().List()) != 0 || down.count(xrayToolRemember) != 0 {
		t.Fatal("unavailable x-ray opened an issue or wrote")
	}
	if rows := a.events.List(); len(rows) != 1 || rows[0].Outcome != "unavailable" || rows[0].Memory != issue.MemoryUnwritten {
		t.Fatalf("rows = %+v", rows)
	}

	caller := newFake()
	caller.lookupErr = fmt.Errorf("%w: temporary lookup failure", mcpclient.ErrToolFailed)
	broken, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	broken.ingest(context.Background(), warn("uid-lookup", "web-0", "LearnHigh", "note", "1", 1))
	if len(broken.Store().List()) != 0 || caller.count(xrayToolRemember) != 0 {
		t.Fatal("lookup failure opened an issue")
	}

	caller.lookupErr = nil
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	empty, buf := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	empty.ingest(context.Background(), warn("", "web-0", "LearnHigh", "note", "1", 1))
	if caller.count(xrayToolRemember) != 0 || !containsMessage(buf, "evidence skipped: event has no uid") {
		t.Fatalf("empty uid wrote or log = %s", buf.String())
	}
}

func TestEnqueueDropsWhenFullAndCancelDoesNotRetry(t *testing.T) {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	a, _ := testAnalyzer(t, caller, "proc-a", 0.2, 0.5, 0)
	for i := 0; i < queueLength; i++ {
		a.HandleWarning(warn("uid", "web-0", "LearnHigh", "note", "1", 1))
	}
	done := make(chan struct{})
	go func() {
		a.HandleWarning(warn("overflow", "web-0", "LearnHigh", "note", "1", 1))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full queue blocked HandleWarning")
	}

	ctx, cancel := context.WithCancel(context.Background())
	caller.blockRemember = true
	live, _ := testAnalyzer(t, caller, "proc-live", 0.2, 0.5, 0)
	live.Start(ctx)
	live.HandleWarning(warn("uid-block", "web-0", "LearnHigh", "blocked", "1", 1))
	select {
	case <-caller.started:
	case <-time.After(2 * time.Second):
		t.Fatal("remember did not start")
	}
	cancel()
	live.Wait()
	if caller.count(xrayToolRemember) != 2 {
		t.Fatalf("remember calls = %d, want the fact and the issue note", caller.count(xrayToolRemember))
	}
	live.ingest(context.Background(), warn("uid-block", "web-0", "LearnHigh", "blocked", "1", 1))
	if caller.count(xrayToolRemember) != 2 {
		t.Fatalf("cancelled write was retried: %d", caller.count(xrayToolRemember))
	}
	if len(live.Store().List()) != 1 {
		t.Fatal("in-flight verified warning did not open an issue")
	}
}

func TestEvictedEventRowKeepsTheSeriesCount(t *testing.T) {
	log := observe.NewEventLog(1)
	base := observe.EventRecord{Workspace: "ws", Cluster: "c", UID: "uid-1", SeriesCount: 4, Outcome: "issue:iss-1", Memory: issue.MemoryStored}
	if log.Observe(base) != "insert" {
		t.Fatal("insert")
	}
	other := base
	other.UID = "uid-2"
	other.SeriesCount = 1
	if log.Observe(other) != "insert" {
		t.Fatal("second insert")
	}
	if len(log.List()) != 1 {
		t.Fatalf("live = %+v", log.List())
	}
	stale := base
	stale.SeriesCount = 2
	stale.ResourceVersion = "999"
	if log.Observe(stale) != "stale" {
		t.Fatal("evicted uid accepted a lower series count")
	}
	if rows := log.List(); len(rows) != 1 || rows[0].UID != "uid-2" || rows[0].SeriesCount != 1 {
		t.Fatalf("visible rows changed: %+v", rows)
	}
}

func TestRejectedThresholds(t *testing.T) {
	caller := newFake()
	for _, tc := range [][2]float64{{0.5, 0.5}, {0.8, 0.2}, {-0.1, 0.5}, {0.2, 1.5}} {
		if _, err := New(Options{Client: xray.New(caller, "xray", "catalog", "session", zerolog.Nop()), Warning: tc[0], Critical: tc[1]}, zerolog.Nop()); err == nil {
			t.Fatalf("thresholds %v were accepted", tc)
		}
	}
}

func testAnalyzer(t *testing.T, caller *fakeCaller, process string, warning, critical float64, attempts int) (*Analyzer, *bytes.Buffer) {
	t.Helper()
	buf := &bytes.Buffer{}
	a, err := New(Options{
		Client:       xray.New(caller, "xray", "catalog", "session", zerolog.Nop()),
		Workspace:    "kind-alwayson-learn",
		Cluster:      "https://127.0.0.1:62961",
		Process:      process,
		Warning:      warning,
		Critical:     critical,
		AttemptLimit: attempts,
		Clock:        fixedClock{at: time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)},
	}, zerolog.New(buf))
	if err != nil {
		t.Fatal(err)
	}
	return a, buf
}

func warn(uid, name, reason, note, rv string, count int32) controller.Summary {
	return controller.Summary{
		Op: "add", Type: "Warning", Reason: reason, Message: note,
		EventNamespace: "alwayson-learn", EventName: "evt-" + uid, EventUID: uid,
		ResourceVersion: rv, InvolvedKind: "Pod", InvolvedNamespace: "alwayson-learn",
		InvolvedName: name, Count: count, Delivery: controller.DeliveryEvent,
	}
}

func containsMessage(buf *bytes.Buffer, want string) bool {
	for _, msg := range logMessages(buf.String()) {
		if msg == want {
			return true
		}
	}
	return false
}

func logMessages(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		msg, _ := rec["message"].(string)
		out = append(out, msg)
	}
	return out
}

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

const xrayToolRemember = "remember"

type savedNote struct {
	text     string
	attrs    string
	attrsMap map[string]string
}

type fakeCaller struct {
	mu            sync.Mutex
	connected     bool
	tools         []mcpclient.ToolInfo
	services      map[string]map[string]any
	notes         []savedNote
	rememberErr   error
	lookupErr     error
	blockRemember bool
	started       chan struct{}
	once          sync.Once
	calls         []string
}

func newFake() *fakeCaller {
	return &fakeCaller{
		connected: true,
		services:  map[string]map[string]any{},
		started:   make(chan struct{}),
		tools: []mcpclient.ToolInfo{
			{Name: "search_graph", Description: "search"},
			{Name: "get_graph_node", Description: "node"},
			{Name: "recall", Description: "recall"},
			{Name: "remember", Description: "Write one note into your own notes (the \"session\" map) so a later conversation can recall it."},
		},
	}
}

func (f *fakeCaller) HasServer(string) bool { return f.connected }

func (f *fakeCaller) ListTools(context.Context, string) ([]mcpclient.ToolInfo, error) {
	return f.tools, nil
}

func (f *fakeCaller) CallTool(ctx context.Context, _, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, tool)
	f.mu.Unlock()
	switch tool {
	case "remember":
		if f.blockRemember {
			f.once.Do(func() { close(f.started) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if f.rememberErr != nil {
			return nil, f.rememberErr
		}
		attrs, _ := args["attrs"].(string)
		note := savedNote{text: args["text"].(string), attrs: attrs, attrsMap: parseAttr(attrs)}
		f.mu.Lock()
		f.notes = append(f.notes, note)
		f.mu.Unlock()
		return jsonResult(map[string]any{"map": "session", "qn": "session//memory/n::n", "expires": "2026-12-12T00:00:00Z"}), nil
	case "search_graph":
		return jsonResult(map[string]any{"results": f.search(args["attr"].(string))}), nil
	case "get_graph_node":
		return f.node(args["qn"].(string))
	default:
		return jsonResult(map[string]any{}), nil
	}
}

func (f *fakeCaller) node(qn string) (*mcp.CallToolResult, error) {
	if f.lookupErr != nil && strings.Contains(qn, "catalog.catalog.json") {
		return nil, f.lookupErr
	}
	if strings.Contains(qn, "catalog.catalog.json") {
		name := qn[strings.LastIndex(qn, "::")+2:]
		f.mu.Lock()
		node, ok := f.services[name]
		f.mu.Unlock()
		if !ok {
			return nil, errors.New("node not found")
		}
		return jsonResult(node), nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, note := range f.notes {
		id := "session//memory/" + itoa(i) + "::" + itoa(i)
		if qn == id {
			return jsonResult(map[string]any{"qn": qn, "kind": "Memory", "title": "note", "attrs": note.attrsMap}), nil
		}
	}
	return nil, errors.New("node not found")
}

func (f *fakeCaller) search(attr string) []any {
	key, value, _ := strings.Cut(attr, "=")
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []any
	for i, note := range f.notes {
		if note.attrsMap[key] != value {
			continue
		}
		id := "session//memory/" + itoa(i) + "::" + itoa(i)
		out = append(out, map[string]any{"qn": id, "kind": "Memory"})
	}
	return out
}

func (f *fakeCaller) count(tool string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == tool {
			n++
		}
	}
	return n
}

func (f *fakeCaller) saved() []savedNote {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]savedNote(nil), f.notes...)
	return out
}

func serviceNode(name, blast string) map[string]any {
	attrs := map[string]any{"tier": "1", "team": "learn"}
	if blast != "" {
		attrs["blast_radius"] = blast
	}
	return map[string]any{
		"qn": xray.CatalogQN("catalog", name), "title": name, "kind": "Service", "attrs": attrs,
		"calls": []any{"catalog//catalog.catalog.json::payments"},
	}
}

func parseAttr(raw string) map[string]string {
	out := map[string]string{}
	if raw == "" {
		return out
	}
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(part, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func jsonResult(body any) *mcp.CallToolResult {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
