// Package analyzer is the ingest path from a logged Warning to an issue.
//
// HandleWarning only enqueues. One goroutine resolves the involved object
// through the existing x-ray client, remembers an observed fact at most once,
// and opens or appends an issue when the service and blast radius are both
// verified. A failed memory write is recorded as degradation and does not
// block that issue. A second goroutine may ask the decision model about a
// newly created issue. That call does not close the issue, and a model
// failure leaves the starting severity in place.
package analyzer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/usage"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

const queueLength = 32

// Clock provides the current time. Tests inject a fixed clock.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// Options configure the only Warning handler.
type Options struct {
	Client       *xray.Client
	Store        *issue.Store
	Events       *observe.EventLog
	Services     *observe.ServiceCache
	Workspace    string
	Cluster      string
	Process      string
	Warning      float64
	Critical     float64
	Clock        Clock
	AttemptLimit int
	// Decider scores a newly created issue. Nil keeps the starting severity.
	Decider Decider
	// Decisions enables the model call. False records a fallback and does not call.
	Decisions bool
	// DisabledReason is the fallback recorded when Decisions is false.
	DisabledReason string
	// DecisionTimeout bounds one model call. Zero uses 20s.
	DecisionTimeout time.Duration
	// DecisionQueue is the bound of the decision queue. Zero uses 32.
	DecisionQueue int
	// MaxDecisionRequests and MaxDecisionTokens are the process budgets.
	// Zero uses 32 requests and 50000 tokens.
	MaxDecisionRequests int
	MaxDecisionTokens   int
	// Recaller loads typed history. Nil reads other issues from the store.
	Recaller Recaller
	// Policy loads typed prior knowledge. Nil sends no policy block.
	Policy PolicySource
	// RecallTimeout bounds that load. Zero uses 2s.
	RecallTimeout time.Duration
	// Usage counts decision attempts. Nil leaves counting off.
	Usage *usage.Tracker
	// Objects reads Kubernetes metadata. Nil keeps exact-name catalog lookup.
	Objects ObjectReader
	// Rules gates warning issues when the operator enabled them. Nil matches nothing.
	Rules *rules.Store
	// Patterns counts repeated warnings. Nil leaves prediction off. It does not open issues.
	Patterns interface {
		Observe(workspace, cluster, service, reason, uid string, at time.Time)
	}
}

// Analyzer consumes logged Warnings and dedup summaries.
type Analyzer struct {
	client    *xray.Client
	store     *issue.Store
	events    *observe.EventLog
	services  *observe.ServiceCache
	attempts  *attemptLedger
	workspace string
	cluster   string
	process   string
	warnTh    float64
	critTh    float64
	clock     Clock
	log       zerolog.Logger

	queue          chan controller.Summary
	decide         chan decisionJob
	decider        Decider
	decisions      bool
	disabledReason string
	timeout        time.Duration
	recallTimeout  time.Duration
	recaller       Recaller
	policy         PolicySource
	budget         *tokenBudget
	usage          *usage.Tracker
	resolver       *Resolver
	rules          *rules.Store
	patterns       interface {
		Observe(workspace, cluster, service, reason, uid string, at time.Time)
	}
	decisionLog zerolog.Logger
	mu          sync.Mutex
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

// New builds an analyzer. The caller starts it. Thresholds must be finite,
// inside [0, 1], and warning must be below critical.
func New(opts Options, log zerolog.Logger) (*Analyzer, error) {
	if err := validateThresholds(opts.Warning, opts.Critical); err != nil {
		return nil, err
	}
	if opts.Store == nil {
		opts.Store = issue.NewStore()
	}
	if opts.Events == nil {
		opts.Events = observe.NewEventLog(0)
	}
	if opts.Services == nil {
		opts.Services = observe.NewServiceCache(0)
	}
	if opts.Clock == nil {
		opts.Clock = realClock{}
	}
	process := strings.TrimSpace(opts.Process)
	if process == "" {
		process = newProcessID()
	}
	timeout := opts.DecisionTimeout
	if timeout <= 0 {
		timeout = defaultDecisionTimeout
	}
	recallTimeout := opts.RecallTimeout
	if recallTimeout <= 0 {
		recallTimeout = defaultRecallTimeout
	}
	queueSize := opts.DecisionQueue
	if queueSize <= 0 {
		queueSize = decisionQueueLength
	}
	reason := strings.TrimSpace(opts.DisabledReason)
	if reason == "" {
		reason = fallbackDisabled
	}
	store := opts.Store
	recaller := opts.Recaller
	if recaller == nil {
		recaller = storeRecaller{store: store}
	}
	return &Analyzer{
		client:         opts.Client,
		store:          store,
		events:         opts.Events,
		services:       opts.Services,
		attempts:       newAttemptLedger(opts.AttemptLimit),
		workspace:      strings.TrimSpace(opts.Workspace),
		cluster:        strings.TrimSpace(opts.Cluster),
		process:        process,
		warnTh:         opts.Warning,
		critTh:         opts.Critical,
		clock:          opts.Clock,
		log:            log.With().Str("component", "analyzer").Str("process", process).Logger(),
		decisionLog:    log.With().Str("component", "decision").Str("process", process).Logger(),
		queue:          make(chan controller.Summary, queueLength),
		decide:         make(chan decisionJob, queueSize),
		decider:        opts.Decider,
		decisions:      opts.Decisions,
		disabledReason: reason,
		timeout:        timeout,
		recallTimeout:  recallTimeout,
		recaller:       recaller,
		policy:         opts.Policy,
		budget:         newBudget(opts.MaxDecisionRequests, opts.MaxDecisionTokens),
		usage:          opts.Usage,
		resolver:       &Resolver{Reader: opts.Objects},
		rules:          opts.Rules,
		patterns:       opts.Patterns,
	}, nil
}

func validateThresholds(warning, critical float64) error {
	if !validThreshold(warning) || !validThreshold(critical) || warning >= critical {
		return fmt.Errorf("invalid blast thresholds warning=%v critical=%v", warning, critical)
	}
	return nil
}

func validThreshold(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

// Process is the instance scope stamped on persisted issue references.
func (a *Analyzer) Process() string {
	if a == nil {
		return ""
	}
	return a.process
}

// Store returns the in-memory issue store.
func (a *Analyzer) Store() *issue.Store {
	if a == nil {
		return nil
	}
	return a.store
}

// Start runs the single ingest goroutine until ctx is cancelled.
func (a *Analyzer) Start(ctx context.Context) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	a.ctx = runCtx
	a.cancel = cancel
	a.wg.Add(2)
	go func() {
		defer a.wg.Done()
		a.loop(runCtx)
	}()
	go func() {
		defer a.wg.Done()
		a.decideLoop(runCtx)
	}()
}

// Wait cancels the ingest goroutine and returns after it exits.
// Queued warnings that have not started are left unprocessed.
func (a *Analyzer) Wait() {
	if a == nil {
		return
	}
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}

// HandleWarning implements controller.WarningHandler. A full queue drops the
// warning and returns. It does not call x-ray.
func (a *Analyzer) HandleWarning(s controller.Summary) {
	if a == nil {
		return
	}
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx != nil {
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
	select {
	case a.queue <- s:
	default:
		a.log.Warn().
			Str("event.uid", s.EventUID).
			Str("event.name", s.EventName).
			Str("involved.name", s.InvolvedName).
			Msg("analyzer enqueue dropped")
	}
}

func (a *Analyzer) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-a.queue:
			a.ingest(ctx, s)
		}
	}
}

func (a *Analyzer) ingest(ctx context.Context, s controller.Summary) {
	if (s.Type != "" && s.Type != "Warning") || s.Op == "delete" {
		return
	}
	if strings.TrimSpace(s.EventUID) == "" {
		a.log.Warn().Str("event.name", s.EventName).Msg("evidence skipped: event has no uid")
		return
	}
	if a.client == nil {
		a.track(s, "", "unavailable", issue.MemoryUnwritten)
		a.log.Warn().Str("event.uid", s.EventUID).Msg("xray unavailable")
		return
	}
	if err := a.client.Discover(ctx); err != nil {
		a.track(s, "", "unavailable", issue.MemoryUnwritten)
		a.log.Warn().Err(err).Str("event.uid", s.EventUID).Msg("xray unavailable")
		return
	}
	svc, how, err := a.resolveService(ctx, s)
	if err != nil {
		a.track(s, "", "lookup_failed", issue.MemoryUnwritten)
		a.log.Warn().Err(err).Str("event.uid", s.EventUID).Str("involved.name", s.InvolvedName).Msg("xray lookup failed")
		return
	}
	if svc == nil {
		outcome := "unknown_service"
		if how == "ambiguous" || how == "read_error" {
			outcome = how
		}
		mem := a.rememberFact(ctx, s, nil)
		a.track(s, "", outcome, mem)
		a.log.Info().Str("event.uid", s.EventUID).Str("involved.name", s.InvolvedName).Str("resolution", how).Str("memory", mem).Msg("service unresolved")
		return
	}
	a.services.Put(serviceRecord(a.cluster, svc, a.now()))
	if !issue.KnownBlast(svc.Blast, svc.BlastKnown) {
		mem := a.rememberFact(ctx, s, svc)
		a.track(s, svc.Name, "unknown_blast", mem)
		a.log.Info().Str("event.uid", s.EventUID).Str("service", svc.Name).Str("qn", svc.QN).Str("memory", mem).Msg("blast radius unknown")
		return
	}
	sev := issue.FromBlast(svc.Blast, a.warnTh, a.critTh)
	mem := a.rememberFact(ctx, s, svc)
	if a.patterns != nil {
		a.patterns.Observe(a.workspace, a.cluster, svc.Name, s.Reason, s.EventUID, a.now())
	}
	if sev == issue.Warning && a.rules != nil {
		if rule, ok := a.rules.Apply(a.workspace, string(sev), svc.Name, s); ok {
			a.track(s, svc.Name, "rule:"+rule.Action+":"+rule.ID, mem)
			a.log.Info().Str("event.uid", s.EventUID).Str("service", svc.Name).Str("rule", rule.ID).Str("action", rule.Action).Msg("warning matched an operator rule")
			return
		}
	}
	if sev == issue.Info {
		a.track(s, svc.Name, "remembered", mem)
		a.log.Info().
			Str("event.uid", s.EventUID).
			Str("service", svc.Name).
			Float64("blast_radius", svc.Blast).
			Str("memory", mem).
			Msg("remembered event, blast below warning threshold")
		return
	}
	res := a.store.OpenOrAppend(incidentKey(a.workspace, a.cluster, svc.Name, s), a.process, serviceInfo(svc), eventRef(s, a.now()), sev, a.now())
	if res.Full {
		a.track(s, svc.Name, "issue_store_full", mem)
		a.log.Warn().Str("event.uid", s.EventUID).Str("service", svc.Name).Msg("issue store full; incident was not opened")
		return
	}
	if res.Stale {
		a.track(s, svc.Name, a.outcome(res.Issue.ID), a.memoryOf(res.Issue))
		return
	}
	if res.Duplicate {
		a.track(s, svc.Name, a.outcome(res.Issue.ID), a.memoryOf(res.Issue))
		return
	}
	if _, ok := a.store.RecordMemory(res.Issue.ID, s.EventUID, s.Count, mem); ok {
		if cur, found := a.store.Get(res.Issue.ID); found {
			res.Issue = cur
		}
	}
	if res.FirstUID {
		note := a.rememberIssue(ctx, res.Issue, s.EventUID, mem == issue.MemoryStored)
		if _, ok := a.store.RecordNote(res.Issue.ID, note); ok {
			if cur, found := a.store.Get(res.Issue.ID); found {
				res.Issue = cur
			}
		}
	}
	a.track(s, svc.Name, a.outcome(res.Issue.ID), a.memoryOf(res.Issue))
	ev := a.log.Info().
		Str("issue.id", res.Issue.ID).
		Str("issue_ref", res.Issue.Ref()).
		Str("service", svc.Name).
		Str("severity", string(res.Issue.Severity)).
		Int("occurrences", len(res.Issue.Events)).
		Int32("series", s.Count).
		Int("suppressed", s.Suppressed).
		Str("memory", a.memoryOf(res.Issue)).
		Float64("blast_radius", svc.Blast)
	if res.Created {
		a.offerDecision(res.Issue)
		if mem == issue.MemoryStored {
			ev.Msg("issue opened")
			return
		}
		ev.Msg("issue opened; fact note was not stored")
		return
	}
	ev.Msg("issue occurrence appended")
}

func (a *Analyzer) outcome(id string) string {
	if id == "" {
		return "unavailable"
	}
	return "issue:" + id
}

func (a *Analyzer) memoryOf(iss issue.Issue) string {
	if iss.Memory == "" {
		return issue.MemoryUnwritten
	}
	return iss.Memory
}

func (a *Analyzer) rememberFact(ctx context.Context, s controller.Summary, svc *xray.Service) string {
	key := strings.Join([]string{"event", a.workspace, a.cluster, s.EventUID}, "\x00")
	switch a.attempts.reserve(key) {
	case reserveStored:
		return issue.MemoryStored
	case reserveFailed:
		return issue.MemoryDegraded
	case reserveFull:
		a.log.Warn().Str("event.uid", s.EventUID).Msg("attempted-write state full; observed fact was not stored")
		return issue.MemoryDegraded
	}
	exists, err := a.client.EvidenceExists(ctx, a.workspace, a.cluster, s.EventUID)
	if err != nil {
		a.attempts.forget(key)
		a.log.Warn().Err(err).Str("event.uid", s.EventUID).Msg("observed fact was not stored")
		return issue.MemoryDegraded
	}
	if exists {
		a.attempts.succeed(key)
		a.log.Info().Str("event.uid", s.EventUID).Str("workspace", a.workspace).Str("cluster", a.cluster).Msg("observed fact already stored")
		return issue.MemoryStored
	}
	attrs, err := factAttrs(a.workspace, a.cluster, s, svc)
	if err != nil {
		a.attempts.forget(key)
		a.log.Warn().Err(err).Str("event.uid", s.EventUID).Msg("observed fact was not stored")
		return issue.MemoryDegraded
	}
	saved, err := a.client.RememberOnce(ctx, factText(s, svc), factTitle(s), attrs)
	if err != nil {
		a.log.Warn().Err(err).Str("event.uid", s.EventUID).Msg("observed fact was not stored")
		return issue.MemoryDegraded
	}
	a.attempts.succeed(key)
	a.log.Info().
		Str("event.uid", s.EventUID).
		Str("map", saved.Map).
		Str("qn", saved.QN).
		Str("workspace", a.workspace).
		Str("cluster", a.cluster).
		Msg("observed fact stored")
	return issue.MemoryStored
}

func (a *Analyzer) rememberIssue(ctx context.Context, iss issue.Issue, uid string, factStored bool) string {
	key := strings.Join([]string{"issue", a.process, iss.ID, uid}, "\x00")
	switch a.attempts.reserve(key) {
	case reserveStored:
		return issue.MemoryStored
	case reserveFailed, reserveFull:
		a.log.Warn().Str("issue_ref", iss.Ref()).Str("event.uid", uid).Msg("issue note was not stored")
		return issue.MemoryDegraded
	}
	exists, err := a.client.IssueNoteExists(ctx, a.process, iss.ID, a.workspace, a.cluster, uid)
	if err != nil {
		a.attempts.forget(key)
		a.log.Warn().Err(err).Str("issue_ref", iss.Ref()).Msg("issue note was not stored")
		return issue.MemoryDegraded
	}
	if exists {
		a.attempts.succeed(key)
		a.log.Info().Str("issue_ref", iss.Ref()).Str("event.uid", uid).Msg("issue note already stored")
		return issue.MemoryStored
	}
	attrs, err := issueAttrs(iss, uid)
	if err != nil {
		a.attempts.forget(key)
		a.log.Warn().Err(err).Str("issue_ref", iss.Ref()).Msg("issue note was not stored")
		return issue.MemoryDegraded
	}
	saved, err := a.client.RememberOnce(ctx, issueText(iss, uid, factStored), "issue "+iss.ID, attrs)
	if err != nil {
		a.log.Warn().Err(err).Str("issue_ref", iss.Ref()).Msg("issue note was not stored")
		return issue.MemoryDegraded
	}
	a.attempts.succeed(key)
	a.log.Info().Str("issue_ref", iss.Ref()).Str("map", saved.Map).Str("qn", saved.QN).Msg("issue note stored")
	return issue.MemoryStored
}

func (a *Analyzer) track(s controller.Summary, serviceName, outcome, memory string) {
	now := a.now()
	action := a.events.Observe(observe.EventRecord{
		Workspace:           a.workspace,
		Cluster:             a.cluster,
		UID:                 s.EventUID,
		ResourceVersion:     s.ResourceVersion,
		Namespace:           s.EventNamespace,
		Name:                s.EventName,
		Reason:              s.Reason,
		Message:             s.Message,
		InvolvedKind:        s.InvolvedKind,
		InvolvedNamespace:   s.InvolvedNamespace,
		InvolvedName:        s.InvolvedName,
		SeriesCount:         s.Count,
		SuppressedCallbacks: s.Suppressed,
		Service:             serviceName,
		Outcome:             outcome,
		Memory:              memory,
		FirstSeen:           now,
		LastSeen:            now,
	})
	if action == "stale" {
		a.log.Info().
			Str("event.uid", s.EventUID).
			Int32("series", s.Count).
			Str("event.resourceVersion", s.ResourceVersion).
			Msg("stale series count ignored")
	}
}

func (a *Analyzer) now() time.Time {
	if a == nil || a.clock == nil {
		return time.Now()
	}
	return a.clock.Now()
}

func incidentKey(workspace, cluster, service string, s controller.Summary) issue.Key {
	return issue.Key{
		Workspace:         workspace,
		Cluster:           cluster,
		Service:           service,
		Reason:            s.Reason,
		InvolvedKind:      s.InvolvedKind,
		InvolvedNamespace: s.InvolvedNamespace,
		InvolvedName:      s.InvolvedName,
	}
}

func eventRef(s controller.Summary, at time.Time) issue.EventRef {
	return issue.EventRef{
		EventNamespace:  s.EventNamespace,
		EventName:       s.EventName,
		EventUID:        s.EventUID,
		ResourceVersion: s.ResourceVersion,
		Reason:          s.Reason,
		Note:            s.Message,
		Count:           s.Count,
		At:              at,
	}
}

func serviceRecord(cluster string, svc *xray.Service, at time.Time) observe.ServiceRecord {
	if svc == nil {
		return observe.ServiceRecord{}
	}
	rec := observe.ServiceRecord{
		Cluster:    cluster,
		Name:       svc.Name,
		QN:         svc.QN,
		Team:       svc.Team,
		Tier:       svc.Tier,
		TierKnown:  svc.TierKnown,
		Blast:      svc.Blast,
		BlastKnown: svc.BlastKnown,
		Downstream: append([]string(nil), svc.Calls...),
		Upstream:   append([]string(nil), svc.CalledBy...),
		Resolved:   at,
	}
	if !svc.BlastKnown {
		rec.Blast = 0
		rec.BlastKnown = false
	}
	return rec
}

func serviceInfo(svc *xray.Service) issue.ServiceInfo {
	if svc == nil {
		return issue.ServiceInfo{}
	}
	info := issue.ServiceInfo{
		Name:       svc.Name,
		QN:         svc.QN,
		Team:       svc.Team,
		Tier:       svc.Tier,
		TierKnown:  svc.TierKnown,
		Blast:      svc.Blast,
		BlastKnown: svc.BlastKnown,
		Downstream: append([]string(nil), svc.Calls...),
		Upstream:   append([]string(nil), svc.CalledBy...),
	}
	if !svc.BlastKnown {
		info.Blast = 0
		info.BlastKnown = false
	}
	return info
}

func factTitle(s controller.Summary) string {
	name := strings.TrimSpace(s.InvolvedName)
	if name == "" {
		name = "event"
	}
	return "warning " + name
}

func newProcessID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("proc-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
