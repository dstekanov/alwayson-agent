package analyzer

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/usage"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func TestDisabledDecisionKeepsTheIssueAndTheStartingRank(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{result: scored(issue.Critical, 0.9, 0.9)}
	a, buf := startDecisionAnalyzer(t, decisionOpts(caller, decider, false))
	a.ingest(context.Background(), warn("uid-1", "web-0", "LearnHigh", "payload-must-stay-out-of-logs", "1", 2))
	got := onlyIssue(t, a)
	if got.Severity != issue.Warning || got.StartingSeverity != issue.Warning || got.Decision.State != issue.DecisionFallback || got.Decision.Fallback != fallbackDisabled {
		t.Fatalf("issue = %+v", got)
	}
	if decider.Calls() != 0 {
		t.Fatalf("decider calls = %d", decider.Calls())
	}
	if strings.Contains(buf.String(), "payload-must-stay-out-of-logs") {
		t.Fatalf("log contains the payload: %s", buf.String())
	}
}

func TestFakeDecisionClampsAndLeavesStartingSeverity(t *testing.T) {
	caller := catalogCaller()
	caller.services["web-0"] = serviceNode("web-0", "0.5")
	decider := &scriptDecider{result: scored(issue.Info, 0.7, 0.4)}
	a, buf := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-1", "web-0", "LearnHigh", "payload-must-stay-out-of-logs", "1", 2))
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool {
		return iss.Decision.State == issue.DecisionApplied
	})
	if got.StartingSeverity != issue.Critical || got.Severity != issue.Warning || got.Decision.Verdict != issue.Info {
		t.Fatalf("clamped issue = %+v", got)
	}
	if !got.Decision.Probability.OK || got.Decision.Probability.Value != 0.7 || !got.Decision.Confidence.OK || got.Decision.Confidence.Value != 0.4 {
		t.Fatalf("scores = %+v", got.Decision)
	}
	if !strings.Contains(buf.String(), `"clamp":true`) || strings.Contains(buf.String(), "payload-must-stay-out-of-logs") {
		t.Fatalf("log = %s", buf.String())
	}
	raw, err := json.Marshal(decider.Inputs()[0])
	if err != nil {
		t.Fatal(err)
	}
	assertPayloadClosed(t, raw)
	if strings.Contains(string(raw), "0.5") {
		t.Fatalf("payload contains the blast radius: %s", raw)
	}
}

func TestPayloadOmitsDerivedNotesBlastAndRecalledProse(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{result: scored(issue.Warning, 0.6, 0.6)}
	a, _ := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-1", "web-0", "LearnHigh", "cluster event text", "1", 2))
	waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	a.ingest(context.Background(), warn("uid-2", "web-0", "LearnOther", "second cluster event", "1", 2))
	waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	inputs := decider.Inputs()
	if len(inputs) != 2 {
		t.Fatalf("inputs = %d", len(inputs))
	}
	raw, _ := json.Marshal(inputs[1])
	assertPayloadClosed(t, raw)
	if strings.Contains(string(raw), "Starting severity") || strings.Contains(string(raw), "remembered prose") || strings.Contains(string(raw), "blast radius") {
		t.Fatalf("payload = %s", raw)
	}
	if len(inputs[1].History) != 1 || inputs[1].History[0].Reason != "LearnHigh" || inputs[1].History[0].IssueRef == "" {
		t.Fatalf("history = %+v", inputs[1].History)
	}
}

func TestTimeoutMalformedAndBudgetLeaveTheIssueOpen(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		caller := catalogCaller()
		decider := &scriptDecider{block: true}
		opts := decisionOpts(caller, decider, true)
		opts.DecisionTimeout = 30 * time.Millisecond
		a, _ := startDecisionAnalyzer(t, opts)
		ctx, cancel := context.WithCancel(context.Background())
		defer a.Wait()
		defer cancel()
		a.Start(ctx)
		a.ingest(context.Background(), warn("uid-t", "web-0", "LearnHigh", "note", "1", 2))
		got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackTimeout })
		if got.Severity != got.StartingSeverity || got.ID == "" {
			t.Fatalf("timeout hid the issue: %+v", got)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		caller := catalogCaller()
		decider := &scriptDecider{err: gemini.ErrInvalidChoice}
		a, _ := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
		ctx, cancel := context.WithCancel(context.Background())
		defer a.Wait()
		defer cancel()
		a.Start(ctx)
		a.ingest(context.Background(), warn("uid-m", "web-0", "LearnHigh", "note", "1", 2))
		got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackInvalidChoice })
		if got.Severity != issue.Warning || got.Decision.Probability.OK {
			t.Fatalf("malformed = %+v", got)
		}
	})
	t.Run("budget", func(t *testing.T) {
		caller := catalogCaller()
		decider := &scriptDecider{result: scored(issue.Warning, 0.5, 0.5)}
		opts := decisionOpts(caller, decider, true)
		opts.MaxDecisionRequests = 1
		a, _ := startDecisionAnalyzer(t, opts)
		ctx, cancel := context.WithCancel(context.Background())
		defer a.Wait()
		defer cancel()
		a.Start(ctx)
		a.ingest(context.Background(), warn("uid-b1", "web-0", "LearnHigh", "note", "1", 2))
		a.ingest(context.Background(), warn("uid-b2", "web", "LearnHigh", "note", "1", 2))
		waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
		second := waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackBudget })
		if second.Severity != issue.Warning || decider.Calls() != 1 || len(a.Store().List()) != 2 {
			t.Fatalf("budget calls=%d second=%+v", decider.Calls(), second)
		}
	})
	t.Run("failed request counts", func(t *testing.T) {
		caller := catalogCaller()
		decider := &scriptDecider{block: true}
		opts := decisionOpts(caller, decider, true)
		opts.DecisionTimeout = 30 * time.Millisecond
		opts.MaxDecisionRequests = 1
		a, _ := startDecisionAnalyzer(t, opts)
		ctx, cancel := context.WithCancel(context.Background())
		defer a.Wait()
		defer cancel()
		a.Start(ctx)
		a.ingest(context.Background(), warn("uid-f1", "web-0", "LearnHigh", "note", "1", 2))
		waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackTimeout })
		a.ingest(context.Background(), warn("uid-f2", "web", "LearnHigh", "note", "1", 2))
		second := waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackBudget })
		if decider.Calls() != 1 || second.Severity != issue.Warning || len(a.Store().List()) != 2 {
			t.Fatalf("failed request was not counted: calls=%d second=%+v", decider.Calls(), second)
		}
	})
	t.Run("token budget", func(t *testing.T) {
		caller := catalogCaller()
		decider := &scriptDecider{result: scored(issue.Warning, 0.5, 0.5)}
		opts := decisionOpts(caller, decider, true)
		opts.MaxDecisionTokens = 1
		a, _ := startDecisionAnalyzer(t, opts)
		ctx, cancel := context.WithCancel(context.Background())
		defer a.Wait()
		defer cancel()
		a.Start(ctx)
		a.ingest(context.Background(), warn("uid-tok", "web-0", "LearnHigh", "note", "1", 2))
		got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackBudget })
		if decider.Calls() != 0 || got.Severity != issue.Warning {
			t.Fatalf("token budget = %+v calls=%d", got, decider.Calls())
		}
	})
}

func TestSlowRecallDoesNotBlockIngestOrHideTheIssue(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{result: scored(issue.Warning, 0.55, 0.55)}
	gate := &gateRecaller{entered: make(chan struct{}, 1), release: make(chan struct{})}
	opts := decisionOpts(caller, decider, true)
	opts.Recaller = gate
	opts.RecallTimeout = time.Second
	a, _ := startDecisionAnalyzer(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.HandleWarning(warn("uid-r1", "web-0", "LearnHigh", "note", "1", 2))
	select {
	case <-gate.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("recall did not start")
	}
	a.HandleWarning(warn("uid-r2", "web", "LearnHigh", "note", "1", 2))
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.Store().List()) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(a.Store().List()) != 2 {
		t.Fatal("slow recall blocked the second issue")
	}
	close(gate.release)
	waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
}

func TestAppendDuringTheCallKeepsTheVerdict(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{
		result:  scored(issue.Critical, 0.9, 0.9),
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	a, buf := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-s", "web-0", "LearnHigh", "opening", "1", 2))
	select {
	case <-decider.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("decider did not start")
	}
	a.ingest(context.Background(), warn("uid-s", "web-0", "LearnHigh", "same-second burst", "2", 4))
	close(decider.release)
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	if decider.Calls() != 1 || got.Generation != 2 || got.Decision.Generation != 1 || got.Severity != issue.Critical || got.StartingSeverity != issue.Warning || len(got.Events) != 2 {
		t.Fatalf("calls=%d issue=%+v", decider.Calls(), got)
	}
	if got.Events[1].Count != 4 || got.Events[1].Note != "same-second burst" {
		t.Fatalf("events=%+v", got.Events)
	}
	raw, _ := json.Marshal(decider.Inputs()[0])
	if strings.Contains(string(raw), "same-second burst") || strings.Contains(buf.String(), `"fallback":"stale"`) {
		t.Fatalf("input or log = %s %s", raw, buf.String())
	}
	assertPayloadClosed(t, raw)
}

func TestAppendBeforeDequeueIsScoredOnce(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{
		result:  scored(issue.Warning, 0.4, 0.4),
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	opts := decisionOpts(caller, decider, true)
	opts.DecisionQueue = 4
	a, _ := startDecisionAnalyzer(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-hold", "web-0", "LearnHold", "hold", "1", 1))
	select {
	case <-decider.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("decider did not start")
	}
	a.ingest(context.Background(), warn("uid-q", "web-0", "LearnBurst", "first", "1", 1))
	a.ingest(context.Background(), warn("uid-q", "web-0", "LearnBurst", "queued append", "2", 3))
	close(decider.release)
	got := waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	if decider.Calls() != 2 || got.Generation != 2 || got.Decision.Generation != 2 || len(got.Events) != 2 || got.Severity != issue.Warning {
		t.Fatalf("calls=%d issue=%+v", decider.Calls(), got)
	}
	var scored DecisionInput
	for _, in := range decider.Inputs() {
		if in.Context.Reason == "LearnBurst" {
			scored = in
		}
	}
	if len(scored.Events) != 2 || scored.Events[1].Note != "queued append" || scored.Generation != 2 {
		t.Fatalf("scored=%+v", scored)
	}
}

func TestAppendDuringHistoryIsInTheSnapshot(t *testing.T) {
	caller := catalogCaller()
	store := issue.NewStore()
	gate := &blockingRecall{inner: storeRecaller{store: store}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	decider := &scriptDecider{result: scored(issue.Critical, 0.8, 0.8)}
	opts := decisionOpts(caller, decider, true)
	opts.Store = store
	opts.Recaller = gate
	a, _ := startDecisionAnalyzer(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-h", "web-0", "LearnHigh", "opening", "1", 1))
	select {
	case <-gate.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("recall did not start")
	}
	a.ingest(context.Background(), warn("uid-h", "web-0", "LearnHigh", "during recall", "2", 2))
	a.ingest(context.Background(), warn("uid-sib", "web-0", "LearnOther", "sibling", "1", 1))
	close(gate.release)
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	sib := waitDecision(t, a, "iss-2", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	if decider.Calls() != 2 || got.Generation != 2 || got.Severity != issue.Critical || len(got.Events) != 2 || sib.Decision.State != issue.DecisionApplied {
		t.Fatalf("calls=%d issue=%+v sibling=%+v", decider.Calls(), got, sib)
	}
	var in DecisionInput
	for _, candidate := range decider.Inputs() {
		if candidate.Context.Reason == "LearnHigh" {
			in = candidate
		}
	}
	if len(in.Events) != 2 || in.Events[1].Note != "during recall" || in.Generation != 2 {
		t.Fatalf("input=%+v", in)
	}
	if len(in.History) != 1 || in.History[0].Reason != "LearnOther" {
		t.Fatalf("history=%+v", in.History)
	}
}

func TestCloseDuringTheCallDropsTheVerdict(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{
		result:  scored(issue.Critical, 0.9, 0.9),
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	a, buf := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-c", "web-0", "LearnHigh", "note", "1", 1))
	select {
	case <-decider.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("decider did not start")
	}
	if _, ok := a.Store().Close("iss-1", time.Now()); !ok {
		t.Fatal("close failed")
	}
	close(decider.release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), `"fallback":"inactive"`) {
		time.Sleep(10 * time.Millisecond)
	}
	got := onlyIssue(t, a)
	if got.Status != issue.StatusClosed || got.Decision.State != "" || got.Severity != issue.Warning || decider.Calls() != 1 {
		t.Fatalf("calls=%d issue=%+v", decider.Calls(), got)
	}
}

func TestDecisionCapDoesNotCallTheModel(t *testing.T) {
	caller := catalogCaller()
	now := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	tr := usage.New(usage.Config{Defaults: usage.Limit{RPM: 1}, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-decision-1", usage.ComponentDecision, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, usage.Actual{})
	decider := &scriptDecider{result: scored(issue.Critical, 0.5, 0.5)}
	opts := decisionOpts(caller, decider, true)
	opts.Usage = tr
	a, _ := startDecisionAnalyzer(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-cap", "web-0", "LearnHigh", "note", "1", 1))
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionFallback })
	if decider.Calls() != 0 || got.Severity != issue.Warning || !strings.Contains(got.Decision.Fallback, "model cap reached") {
		t.Fatalf("calls=%d issue=%+v", decider.Calls(), got)
	}
	if tr.Snapshot().Models[0].Requests != 1 {
		t.Fatalf("blocked decision counted a request: %+v", tr.Snapshot().Models[0])
	}
}

func TestQueueFullAndCancelDoNotHideTheIssue(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{
		result:  scored(issue.Critical, 0.8, 0.8),
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	opts := decisionOpts(caller, decider, true)
	opts.DecisionQueue = 1
	a, _ := startDecisionAnalyzer(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	defer a.Wait()
	a.ingest(context.Background(), warn("uid-q1", "web-0", "LearnHigh", "note", "1", 2))
	select {
	case <-decider.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("decider did not start")
	}
	a.ingest(context.Background(), warn("uid-q2", "web", "LearnHigh", "note", "1", 2))
	a.ingest(context.Background(), warn("uid-q3", "payments", "LearnHigh", "note", "1", 2))
	full := waitDecision(t, a, "iss-3", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackQueueFull })
	if full.Severity != issue.Warning || len(a.Store().List()) != 3 {
		t.Fatalf("queue full = %+v list=%d", full, len(a.Store().List()))
	}
	cancel()
	close(decider.release)
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackCancelled })
	if got.Severity != issue.Warning || got.StartingSeverity != issue.Warning {
		t.Fatalf("cancel applied the model: %+v", got)
	}
	if _, ok := a.Store().Get("iss-2"); !ok {
		t.Fatal("cancel removed a queued issue")
	}
}

func TestAppendDoesNotRequestASecondDecision(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{result: scored(issue.Critical, 0.66, 0.66)}
	a, _ := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-a", "web-0", "LearnHigh", "note", "1", 2))
	waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.State == issue.DecisionApplied })
	a.ingest(context.Background(), warn("uid-a", "web-0", "LearnHigh", "note", "2", 5))
	time.Sleep(40 * time.Millisecond)
	got := onlyIssue(t, a)
	if decider.Calls() != 1 || got.Generation != 2 || got.Severity != issue.Critical || got.StartingSeverity != issue.Warning {
		t.Fatalf("append calls=%d issue=%+v", decider.Calls(), got)
	}
}

func TestMissingScoresAreNotApplied(t *testing.T) {
	caller := catalogCaller()
	decider := &scriptDecider{result: ModelResult{Severity: issue.Critical}}
	a, _ := startDecisionAnalyzer(t, decisionOpts(caller, decider, true))
	ctx, cancel := context.WithCancel(context.Background())
	defer a.Wait()
	defer cancel()
	a.Start(ctx)
	a.ingest(context.Background(), warn("uid-z", "web-0", "LearnHigh", "note", "1", 2))
	got := waitDecision(t, a, "iss-1", func(iss issue.Issue) bool { return iss.Decision.Fallback == fallbackInvalidProb })
	if got.Severity != issue.Warning || got.Decision.Probability.OK || got.Decision.Confidence.OK {
		t.Fatalf("missing scores were stored: %+v", got)
	}
}

type scriptDecider struct {
	mu      sync.Mutex
	result  ModelResult
	err     error
	calls   int
	inputs  []DecisionInput
	entered chan struct{}
	release chan struct{}
	block   bool
}

func (d *scriptDecider) Decide(ctx context.Context, in DecisionInput) (ModelResult, error) {
	d.mu.Lock()
	d.calls++
	d.inputs = append(d.inputs, in)
	d.mu.Unlock()
	if d.entered != nil {
		select {
		case d.entered <- struct{}{}:
		default:
		}
	}
	if d.block {
		<-ctx.Done()
		return ModelResult{}, ctx.Err()
	}
	if d.release != nil {
		select {
		case <-ctx.Done():
			return ModelResult{}, ctx.Err()
		case <-d.release:
		}
	}
	if d.err != nil {
		return ModelResult{}, d.err
	}
	return d.result, nil
}

func (d *scriptDecider) Calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

func (d *scriptDecider) Inputs() []DecisionInput {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]DecisionInput(nil), d.inputs...)
}

type blockingRecall struct {
	inner   Recaller
	entered chan struct{}
	release chan struct{}
}

func (b *blockingRecall) Recall(ctx context.Context, iss issue.Issue) ([]HistoryInput, error) {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.release:
		return b.inner.Recall(ctx, iss)
	}
}

type gateRecaller struct {
	entered chan struct{}
	release chan struct{}
}

func (g *gateRecaller) Recall(ctx context.Context, _ issue.Issue) ([]HistoryInput, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g.release:
		return []HistoryInput{{IssueRef: "other/iss-9", Reason: "LearnOld", Object: "Pod ns/web-0", When: "2026-12-05T18:00:00Z"}}, nil
	}
}

func scored(severity issue.Severity, probability, confidence float64) ModelResult {
	return ModelResult{
		Severity:    severity,
		Probability: issue.Measured{Value: probability, OK: true},
		Confidence:  issue.Measured{Value: confidence, OK: true},
		Model:       "fake",
	}
}

func decisionOpts(caller *fakeCaller, decider Decider, enabled bool) Options {
	return Options{
		Client:        xray.New(caller, "xray", "catalog", "session", zerolog.Nop()),
		Workspace:     "kind-alwayson-learn",
		Cluster:       "https://127.0.0.1:62961",
		Process:       "proc-decision",
		Warning:       0.2,
		Critical:      0.5,
		Clock:         fixedClock{at: time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)},
		Decider:       decider,
		Decisions:     enabled,
		DecisionQueue: 8,
	}
}

func startDecisionAnalyzer(t *testing.T, opts Options) (*Analyzer, *syncBuf) {
	t.Helper()
	buf := &syncBuf{}
	a, err := New(opts, zerolog.New(buf).Level(zerolog.TraceLevel))
	if err != nil {
		t.Fatal(err)
	}
	return a, buf
}

type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func catalogCaller() *fakeCaller {
	caller := newFake()
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	caller.services["web"] = serviceNode("web", "0.4")
	caller.services["payments"] = serviceNode("payments", "0.4")
	return caller
}

func onlyIssue(t *testing.T, a *Analyzer) issue.Issue {
	t.Helper()
	got := a.Store().List()
	if len(got) != 1 {
		t.Fatalf("issues = %+v", got)
	}
	return got[0]
}

func waitDecision(t *testing.T, a *Analyzer, id string, ok func(issue.Issue) bool) issue.Issue {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if iss, found := a.Store().Get(id); found && ok(iss) {
			return iss
		}
		time.Sleep(10 * time.Millisecond)
	}
	iss, _ := a.Store().Get(id)
	t.Fatalf("timed out for %s: %+v", id, iss)
	return issue.Issue{}
}

func assertPayloadClosed(t *testing.T, raw []byte) {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(v any) {
		switch typed := v.(type) {
		case map[string]any:
			for key, child := range typed {
				switch strings.ToLower(key) {
				case "starting_severity", "start_severity", "severity", "blast_radius", "blast", "blastradius", "graph_severity", "verdict", "probability", "confidence":
					t.Fatalf("payload key %s", key)
				}
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(body)
	if strings.Contains(string(raw), "0.4") || strings.Contains(strings.ToLower(string(raw)), "blast") {
		t.Fatalf("payload contains a blast value: %s", raw)
	}
}
