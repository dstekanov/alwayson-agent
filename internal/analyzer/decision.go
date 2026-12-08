package analyzer

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/knowledge"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

const (
	decisionQueueLength    = 32
	defaultDecisionTimeout = 20 * time.Second
	defaultRecallTimeout   = 2 * time.Second
	defaultMaxRequests     = 32
	defaultMaxTokens       = 50000
	maxDecisionEvents      = 8
	maxDecisionHistory     = 8
	maxDecisionFieldRunes  = 240
	maxDecisionBytes       = 8192
	questionOverheadTokens = 400
	maxReserveTokens       = 8192
	fallbackDisabled       = "gemini disabled"
	fallbackDecisionsOff   = "decisions disabled"
	fallbackUnavailable    = "decisions unavailable"
	fallbackGeminiDown     = "gemini unavailable"
	fallbackQueueFull      = "queue full"
	fallbackBudget         = "budget exhausted"
	fallbackTimeout        = "timeout"
	fallbackCancelled      = "cancelled"
	fallbackStale          = "stale"
	fallbackInactive       = "inactive"
	fallbackPayload        = "payload limit"
	fallbackInvalidChoice  = "invalid choice"
	fallbackInvalidProb    = "invalid probability"
	fallbackInvalidConf    = "invalid confidence"
	fallbackInconsistent   = "inconsistent decision"
	fallbackDecisionError  = "decision error"
)

// DecisionInput is the only document sent to the decision model.
// It has no starting severity, blast radius, derived issue note, or recalled prose.
type DecisionInput struct {
	Generation uint64         `json:"issue_generation"`
	Workspace  string         `json:"workspace,omitempty"`
	Service    ServiceInput   `json:"service"`
	Context    ContextInput   `json:"context"`
	Events     []EventInput   `json:"events"`
	History    []HistoryInput `json:"history,omitempty"`
	Policy     []PolicyInput  `json:"policy,omitempty"`
}

// PolicyInput is a verified or grounded pattern for this service.
// It has no statement, blast radius, or starting severity.
type PolicyInput struct {
	Key          string   `json:"key"`
	Kind         string   `json:"kind"`
	Service      string   `json:"service,omitempty"`
	Verification string   `json:"verification"`
	Status       string   `json:"status"`
	Effect       string   `json:"effect,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
}

// ServiceInput is the catalog identity the model is allowed to see.
type ServiceInput struct {
	Name       string   `json:"name"`
	Team       string   `json:"team,omitempty"`
	Tier       *int     `json:"tier,omitempty"`
	Upstream   []string `json:"upstream,omitempty"`
	Downstream []string `json:"downstream,omitempty"`
}

// ContextInput is the incident identity without a score.
type ContextInput struct {
	Reason string `json:"reason,omitempty"`
	Object string `json:"object,omitempty"`
}

// EventInput is one occurrence already stored on the issue.
type EventInput struct {
	Reason string `json:"reason,omitempty"`
	Note   string `json:"note,omitempty"`
	Count  int32  `json:"count,omitempty"`
	Object string `json:"object,omitempty"`
}

// HistoryInput is another issue's typed identity. It is not a note body.
type HistoryInput struct {
	IssueRef string `json:"issue_ref,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Object   string `json:"object,omitempty"`
	When     string `json:"when,omitempty"`
}

// ModelResult is a validated model selection, or an error from Decide.
type ModelResult struct {
	Severity     issue.Severity
	Probability  issue.Measured
	Confidence   issue.Measured
	Model        string
	InputTokens  *int
	OutputTokens *int
}

// Decider scores one new issue. Tests supply a fake.
type Decider interface {
	Decide(ctx context.Context, in DecisionInput) (ModelResult, error)
}

// Recaller loads typed history for one issue.
// A slow or failed recall must not block ingestion or remove the issue.
type Recaller interface {
	Recall(ctx context.Context, iss issue.Issue) ([]HistoryInput, error)
}

// PolicySource loads typed prior knowledge. A failure leaves policy empty.
// The result is not a statement and does not change the starting severity by itself.
type PolicySource interface {
	Policy(ctx context.Context, iss issue.Issue) ([]PolicyInput, error)
}

// GeminiDecider adapts the Decisions client. It does not log the payload.
type GeminiDecider struct {
	Client *gemini.Client
}

// Decide implements Decider.
func (d GeminiDecider) Decide(ctx context.Context, in DecisionInput) (ModelResult, error) {
	if d.Client == nil {
		return ModelResult{}, gemini.ErrDisabled
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return ModelResult{}, err
	}
	choice, err := d.Client.Decide(ctx, string(raw))
	if err != nil {
		return ModelResult{}, err
	}
	severity, ok := exactSeverity(choice.Severity)
	if !ok {
		return ModelResult{}, gemini.ErrInvalidChoice
	}
	return ModelResult{
		Severity:     severity,
		Probability:  measuredPtr(choice.Probability),
		Confidence:   measuredPtr(choice.Confidence),
		Model:        choice.Model,
		InputTokens:  choice.InputTokens,
		OutputTokens: choice.OutputTokens,
	}, nil
}

type decisionJob struct {
	id         string
	generation uint64
}

type tokenBudget struct {
	mu          sync.Mutex
	maxRequests int
	maxTokens   int
	requests    int
	tokens      int
}

func newBudget(requests, tokens int) *tokenBudget {
	if requests <= 0 {
		requests = defaultMaxRequests
	}
	if tokens <= 0 {
		tokens = defaultMaxTokens
	}
	return &tokenBudget{maxRequests: requests, maxTokens: tokens}
}

func (b *tokenBudget) reserve(tokens int) bool {
	if b == nil {
		return false
	}
	if tokens < 1 {
		tokens = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.requests >= b.maxRequests || b.tokens+tokens > b.maxTokens {
		return false
	}
	b.requests++
	b.tokens += tokens
	return true
}

func (b *tokenBudget) noteReported(reserved, reported int) {
	if b == nil || reported < 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if reported <= reserved {
		return
	}
	b.tokens += reported - reserved
	if b.tokens > b.maxTokens {
		b.tokens = b.maxTokens
	}
}

func (a *Analyzer) decideLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			a.dropQueued()
			return
		case job := <-a.decide:
			a.decideOne(ctx, job)
		}
	}
}

func (a *Analyzer) dropQueued() {
	for {
		select {
		case job := <-a.decide:
			start := issue.Warning
			if iss, ok := a.store.Get(job.id); ok {
				start = iss.StartingSeverity
				job.generation = iss.Generation
			}
			a.settle(job, start, fallbackUpdate(fallbackCancelled), 0)
		default:
			return
		}
	}
}

func (a *Analyzer) offerDecision(iss issue.Issue) {
	job := decisionJob{id: iss.ID, generation: iss.Generation}
	if !a.decisions || a.decider == nil {
		reason := a.disabledReason
		if reason == "" {
			reason = fallbackDisabled
		}
		if a.decisions && a.decider == nil && reason == fallbackDisabled {
			reason = fallbackGeminiDown
		}
		a.settle(job, iss.StartingSeverity, fallbackUpdate(reason), 0)
		return
	}
	select {
	case a.decide <- job:
	default:
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackQueueFull), 0)
	}
}

func (a *Analyzer) decideOne(ctx context.Context, job decisionJob) {
	started := time.Now()
	iss, ok := a.store.Get(job.id)
	if !ok {
		return
	}
	if iss.Status != issue.StatusOpen || iss.Decision.State != "" {
		if iss.Status != issue.StatusOpen {
			a.logDecision(job, iss.StartingSeverity, fallbackUpdate(fallbackInactive), time.Since(started), false)
		}
		return
	}
	history := a.loadHistory(ctx, iss)
	policy := a.loadPolicy(ctx, iss)
	if ctx.Err() != nil {
		if cur, found := a.store.Get(job.id); found {
			iss = cur
			job.generation = cur.Generation
		}
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackCancelled), time.Since(started))
		return
	}
	iss, ok = a.store.Get(job.id)
	if !ok {
		return
	}
	if iss.Status != issue.StatusOpen {
		a.logDecision(job, iss.StartingSeverity, fallbackUpdate(fallbackInactive), time.Since(started), false)
		return
	}
	if iss.Decision.State != "" {
		return
	}
	// The enqueue generation is not a gate. This is the snapshot the model sees.
	job.generation = iss.Generation
	input, err := buildInput(iss, history, policy)
	if err != nil {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackPayload), time.Since(started))
		return
	}
	reserved := estimateTokens(input)
	lease, capErr := a.beginUsage(int64(reserved))
	if capErr != nil {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(usage.UserMessage(capErr)), time.Since(started))
		return
	}
	if !a.budget.reserve(reserved) {
		a.releaseUsage(lease)
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackBudget), time.Since(started))
		return
	}
	dctx, cancel := context.WithTimeout(ctx, a.timeout)
	result, err := a.decider.Decide(dctx, input)
	cancel()
	latency := time.Since(started)
	a.finishUsage(lease, result, err, latency)
	if ctx.Err() != nil {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackCancelled), latency)
		return
	}
	if err != nil {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(classifyDecision(err)), latency)
		return
	}
	if result.InputTokens != nil {
		a.budget.noteReported(reserved, *result.InputTokens)
	}
	if !result.Probability.OK {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackInvalidProb), latency)
		return
	}
	if !result.Confidence.OK {
		a.settle(job, iss.StartingSeverity, fallbackUpdate(fallbackInvalidConf), latency)
		return
	}
	final := issue.Clamp(iss.StartingSeverity, result.Severity)
	a.settle(job, iss.StartingSeverity, issue.DecisionUpdate{
		State:       issue.DecisionApplied,
		Verdict:     result.Severity,
		Severity:    final,
		Confidence:  result.Confidence,
		Probability: result.Probability,
		Model:       result.Model,
		Reason:      "selected choice " + string(result.Severity),
	}, latency)
}

func (a *Analyzer) beginUsage(est int64) (usage.Lease, error) {
	if a == nil || a.usage == nil {
		return usage.Lease{}, nil
	}
	return a.usage.Begin("gemini-decision-1", usage.ComponentDecision, est)
}

func (a *Analyzer) releaseUsage(lease usage.Lease) {
	if a != nil && a.usage != nil {
		a.usage.Release(lease)
	}
}

func (a *Analyzer) finishUsage(lease usage.Lease, result ModelResult, err error, latency time.Duration) {
	if a == nil || a.usage == nil {
		return
	}
	act := usage.Actual{ProviderModel: result.Model, Latency: latency, Err: err != nil}
	if result.InputTokens != nil && result.OutputTokens != nil {
		in := int64(*result.InputTokens)
		out := int64(*result.OutputTokens)
		think := int64(0)
		act.Input, act.Output, act.Thinking = &in, &out, &think
	}
	a.usage.Finish(lease, act)
}

func (a *Analyzer) loadPolicy(ctx context.Context, iss issue.Issue) []PolicyInput {
	if a.policy == nil {
		return nil
	}
	recallCtx, cancel := context.WithTimeout(ctx, a.recallTimeout)
	defer cancel()
	rows, err := a.policy.Policy(recallCtx, iss)
	if err != nil {
		return nil
	}
	return rows
}

func boundPolicy(items []PolicyInput) []PolicyInput {
	if len(items) == 0 {
		return nil
	}
	if len(items) > maxDecisionHistory {
		items = items[:maxDecisionHistory]
	}
	out := make([]PolicyInput, 0, len(items))
	for _, item := range items {
		if item.Effect == "" || item.Key == "" {
			continue
		}
		row := PolicyInput{
			Key: bound(item.Key), Kind: bound(item.Kind), Service: bound(item.Service),
			Verification: bound(item.Verification), Status: bound(item.Status), Effect: bound(item.Effect),
			Evidence: boundList(item.Evidence),
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// PolicyFromNotes converts reflection notes into decision policy for one issue.
// The statement is not copied. Blast radius and severity are not read.
func PolicyFromNotes(notes []knowledge.Note, iss issue.Issue, now time.Time) []PolicyInput {
	view := knowledge.Project(notes, knowledge.Query{
		Workspace: iss.Workspace, Cluster: iss.Cluster, Now: now, Limit: maxDecisionHistory,
	})
	rows := knowledge.MatchPolicy(view.Items, iss.Workspace, iss.Cluster, iss.Key.Service)
	out := make([]PolicyInput, 0, len(rows))
	for _, row := range rows {
		out = append(out, PolicyInput{
			Key: row.Key, Kind: row.Kind, Service: row.Service, Verification: row.Verification,
			Status: row.Status, Effect: row.Effect, Evidence: row.Evidence,
		})
	}
	return out
}

func (a *Analyzer) loadHistory(ctx context.Context, iss issue.Issue) []HistoryInput {
	if a.recaller == nil {
		return nil
	}
	recallCtx, cancel := context.WithTimeout(ctx, a.recallTimeout)
	defer cancel()
	history, err := a.recaller.Recall(recallCtx, iss)
	if err != nil {
		return nil
	}
	return history
}

func (a *Analyzer) settle(job decisionJob, start issue.Severity, upd issue.DecisionUpdate, latency time.Duration) {
	_, status := a.store.ApplyDecision(job.id, job.generation, upd, a.now())
	switch status {
	case issue.ApplyWritten:
		clamped := upd.State == issue.DecisionApplied && upd.Verdict != upd.Severity
		a.logDecision(job, start, upd, latency, clamped)
	case issue.ApplyStale:
		a.logDecision(job, start, fallbackUpdate(fallbackStale), latency, false)
	case issue.ApplyInactive:
		a.logDecision(job, start, fallbackUpdate(fallbackInactive), latency, false)
	}
}

func (a *Analyzer) logDecision(job decisionJob, start issue.Severity, upd issue.DecisionUpdate, latency time.Duration, clamped bool) {
	severity := start
	if upd.State == issue.DecisionApplied {
		severity = upd.Severity
	}
	ev := a.decisionLog.Info().
		Str("issue.id", job.id).
		Uint64("generation", job.generation).
		Str("starting_severity", string(start)).
		Str("severity", string(severity)).
		Bool("clamp", clamped).
		Int64("latency_ms", latency.Milliseconds())
	if upd.Verdict != "" {
		ev = ev.Str("verdict", string(upd.Verdict))
	}
	if upd.Probability.OK {
		ev = ev.Float64("probability", upd.Probability.Value)
	}
	if upd.Confidence.OK {
		ev = ev.Float64("confidence", upd.Confidence.Value)
	}
	if upd.Model != "" {
		ev = ev.Str("model", upd.Model)
	}
	if upd.Fallback != "" {
		ev = ev.Str("fallback", upd.Fallback)
	}
	ev.Msg("decision")
}

func fallbackUpdate(reason string) issue.DecisionUpdate {
	return issue.DecisionUpdate{State: issue.DecisionFallback, Fallback: reason}
}

func classifyDecision(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fallbackTimeout
	case errors.Is(err, context.Canceled):
		return fallbackCancelled
	case errors.Is(err, gemini.ErrInvalidChoice):
		return fallbackInvalidChoice
	case errors.Is(err, gemini.ErrInvalidProbability):
		return fallbackInvalidProb
	case errors.Is(err, gemini.ErrInvalidConfidence):
		return fallbackInvalidConf
	case errors.Is(err, gemini.ErrInconsistent):
		return fallbackInconsistent
	default:
		return fallbackDecisionError
	}
}

func buildInput(iss issue.Issue, history []HistoryInput, policy []PolicyInput) (DecisionInput, error) {
	in := DecisionInput{
		Generation: iss.Generation,
		Workspace:  bound(iss.Workspace),
		Service: ServiceInput{
			Name:       bound(iss.Service.Name),
			Team:       bound(iss.Service.Team),
			Upstream:   boundList(iss.Service.Upstream),
			Downstream: boundList(iss.Service.Downstream),
		},
		Context: ContextInput{
			Reason: bound(iss.Key.Reason),
			Object: bound(objectText(iss.Key.InvolvedKind, iss.Key.InvolvedNamespace, iss.Key.InvolvedName)),
		},
		Events:  eventInputs(iss),
		History: boundHistory(history),
		Policy:  boundPolicy(policy),
	}
	if iss.Service.TierKnown {
		tier := iss.Service.Tier
		in.Service.Tier = &tier
	}
	return fitInput(in)
}

func eventInputs(iss issue.Issue) []EventInput {
	events := iss.Events
	if len(events) > maxDecisionEvents {
		kept := []issue.EventRef{events[0]}
		kept = append(kept, events[len(events)-(maxDecisionEvents-1):]...)
		events = kept
	}
	object := objectText(iss.Key.InvolvedKind, iss.Key.InvolvedNamespace, iss.Key.InvolvedName)
	out := make([]EventInput, 0, len(events))
	for _, ev := range events {
		out = append(out, EventInput{
			Reason: bound(ev.Reason),
			Note:   bound(ev.Note),
			Count:  ev.Count,
			Object: bound(object),
		})
	}
	return out
}

func boundHistory(items []HistoryInput) []HistoryInput {
	if len(items) == 0 {
		return nil
	}
	if len(items) > maxDecisionHistory {
		items = items[:maxDecisionHistory]
	}
	out := make([]HistoryInput, 0, len(items))
	for _, item := range items {
		out = append(out, HistoryInput{
			IssueRef: bound(item.IssueRef),
			Reason:   bound(item.Reason),
			Object:   bound(item.Object),
			When:     bound(item.When),
		})
	}
	return out
}

func boundList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	if len(values) > maxDecisionHistory {
		values = values[:maxDecisionHistory]
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, bound(value))
	}
	return out
}

func fitInput(in DecisionInput) (DecisionInput, error) {
	for step := 0; step < 64; step++ {
		raw, err := json.Marshal(in)
		if err != nil {
			return DecisionInput{}, err
		}
		if len(raw) <= maxDecisionBytes {
			return in, nil
		}
		if len(in.History) > 0 {
			in.History = in.History[:len(in.History)-1]
			continue
		}
		if len(in.Policy) > 0 {
			in.Policy = in.Policy[:len(in.Policy)-1]
			continue
		}
		if len(in.Events) > 1 {
			in.Events = append(in.Events[:1], in.Events[2:]...)
			continue
		}
		if shrinkNotes(&in) {
			continue
		}
		return DecisionInput{}, errors.New(fallbackPayload)
	}
	return DecisionInput{}, errors.New(fallbackPayload)
}

func shrinkNotes(in *DecisionInput) bool {
	changed := false
	for i := range in.Events {
		if utf8.RuneCountInString(in.Events[i].Note) > 80 {
			in.Events[i].Note = boundRunes(in.Events[i].Note, 80)
			changed = true
		}
	}
	if changed {
		return true
	}
	for i := range in.Events {
		if in.Events[i].Note != "" {
			in.Events[i].Note = ""
			return true
		}
	}
	return false
}

func estimateTokens(in DecisionInput) int {
	raw, err := json.Marshal(in)
	if err != nil {
		return maxReserveTokens
	}
	n := len(raw)/2 + questionOverheadTokens
	if n < 1 {
		n = 1
	}
	if n > maxReserveTokens {
		n = maxReserveTokens
	}
	return n
}

func bound(value string) string {
	return boundRunes(strings.TrimSpace(value), maxDecisionFieldRunes)
}

func boundRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

func objectText(kind, namespace, name string) string {
	return strings.TrimSpace(kind + " " + namespace + "/" + name)
}

func exactSeverity(value string) (issue.Severity, bool) {
	switch value {
	case string(issue.Info):
		return issue.Info, true
	case string(issue.Warning):
		return issue.Warning, true
	case string(issue.Critical):
		return issue.Critical, true
	default:
		return "", false
	}
}

func measuredPtr(value *float64) issue.Measured {
	if value == nil {
		return issue.Measured{}
	}
	return issue.Measured{Value: *value, OK: true}
}

type storeRecaller struct {
	store *issue.Store
}

func (s storeRecaller) Recall(ctx context.Context, iss issue.Issue) ([]HistoryInput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, nil
	}
	var items []HistoryInput
	for _, other := range s.store.List() {
		if other.ID == iss.ID || other.Key.Service != iss.Key.Service || other.Workspace != iss.Workspace || other.Cluster != iss.Cluster {
			continue
		}
		items = append(items, HistoryInput{
			IssueRef: other.Ref(),
			Reason:   other.Key.Reason,
			Object:   objectText(other.Key.InvolvedKind, other.Key.InvolvedNamespace, other.Key.InvolvedName),
			When:     other.Updated.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].When != items[j].When {
			return items[i].When > items[j].When
		}
		return items[i].IssueRef < items[j].IssueRef
	})
	if len(items) > maxDecisionHistory {
		items = items[:maxDecisionHistory]
	}
	return items, nil
}
