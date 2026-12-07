// Package usage counts Gemini attempts for decision, reflection, chat, and voice.
//
// A call checks the settled counters, then records the provider result after
// the call. In-flight calls are not reserved against the cap, and the check
// itself is serialized. Zero on a field means unlimited. With no --model-limit
// the baseline is DefaultLimit. Costs use PriceTable and are not an invoice.
// A model or a token split that is not in the table stays unknown. Output
// tokens are added only after the provider reports them, so a token cap is
// not a guarantee on the call that is in flight.
package usage

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	ComponentDecision   = "decision"
	ComponentReflection = "reflection"
	ComponentChat       = "chat"
	ComponentVoice      = "voice"

	defaultFlush = time.Minute
)

// ErrCapped is returned when a local cap would be exceeded.
var ErrCapped = errors.New("usage capped")

// CapError is a rejected reservation. Reset is the end of that window.
type CapError struct {
	Model  string
	Limit  string
	Window string
	Reset  time.Time
	Used   int64
	Cap    int64
}

func (e *CapError) Error() string {
	if e == nil {
		return ErrCapped.Error()
	}
	return fmt.Sprintf("model cap reached, resets at %s", e.Reset.UTC().Format(time.RFC3339))
}

func (e *CapError) Unwrap() error { return ErrCapped }

// UserMessage is the text returned to chat and voice.
func UserMessage(err error) string {
	var cap *CapError
	if errors.As(err, &cap) && cap != nil {
		return cap.Error()
	}
	return "model cap reached"
}

// Actual is the provider result for one attempt that was sent.
// Nil token pointers mean the provider did not report that split.
// A non-nil pointer is a reported number, including zero.
type Actual struct {
	ProviderModel string
	Input         *int64
	Output        *int64
	Thinking      *int64
	Unsplit       *int64
	Latency       time.Duration
	Err           bool
	Voice         time.Duration
	AudioBytes    int64
}

// Lease is one in-flight reservation. The zero lease is a no-op.
type Lease struct {
	id        int64
	model     string
	component string
	tokens    int64
	at        time.Time
}

// Config is the process tracker. Defaults and an empty per-model map are unlimited.
type Config struct {
	Defaults   Limit
	PerModel   map[string]Limit
	Namespace  string
	Workspace  string
	Writer     string
	FlushEvery time.Duration
	Memory     Memory
	Now        func() time.Time
	Log        zerolog.Logger
}

// Tracker is safe for concurrent Begin, Finish, and Release.
type Tracker struct {
	mu        sync.Mutex
	cfg       Config
	seq       int64
	gen       uint64
	holds     map[int64]*hold
	days      map[string]*dayBucket
	minutes   map[string]*minBucket
	hours     map[string]*hourBucket
	keyLocks  sync.Map
	capped    []CapEvent
	committed map[string]int
	dirty     map[string]bool
	pending   map[string]pendingWrite
	blocked   map[string]bool
	cleanup   map[string]bool
	provider  map[string]string
	started   time.Time
	loadedAt  time.Time
	flushedAt time.Time
	source    string
	loadErr   string
	flushErr  string
}

type hold struct {
	model     string
	component string
	tokens    int64
	at        time.Time
}

type counts struct {
	Requests     int64
	Errors       int64
	Input        int64
	Output       int64
	Thinking     int64
	Unsplit      int64
	UnknownUsage int64
	VoiceNs      int64
	AudioBytes   int64
	LatencyNs    int64
}

func (c *counts) add(o counts) {
	c.Requests += o.Requests
	c.Errors += o.Errors
	c.Input += o.Input
	c.Output += o.Output
	c.Thinking += o.Thinking
	c.Unsplit += o.Unsplit
	c.UnknownUsage += o.UnknownUsage
	c.VoiceNs += o.VoiceNs
	c.AudioBytes += o.AudioBytes
	c.LatencyNs += o.LatencyNs
}

func (c counts) capTokens() int64 {
	return c.Input + c.Output + c.Thinking + c.Unsplit
}

type dayBucket struct {
	Model      string
	Day        string
	All        counts
	Components map[string]counts
}

type minBucket struct {
	Start  time.Time
	Counts counts
}

type hourBucket struct {
	Start  time.Time
	Counts counts
}

// CapEvent is one rejected reservation.
type CapEvent struct {
	At      time.Time `json:"at"`
	Model   string    `json:"model"`
	Limit   string    `json:"limit"`
	Window  string    `json:"window"`
	ResetAt time.Time `json:"reset_at"`
	Used    int64     `json:"used"`
	Cap     int64     `json:"cap"`
}

// New returns an empty tracker. Load restores today's settled counters.
func New(cfg Config) *Tracker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = defaultFlush
	}
	cfg.Namespace = canonNamespace(cfg.Namespace)
	cfg.Workspace = canonWorkspace(cfg.Workspace)
	if cfg.PerModel == nil {
		cfg.PerModel = map[string]Limit{}
	}
	now := cfg.Now().UTC()
	return &Tracker{
		cfg:       cfg,
		holds:     map[int64]*hold{},
		days:      map[string]*dayBucket{},
		minutes:   map[string]*minBucket{},
		hours:     map[string]*hourBucket{},
		committed: map[string]int{},
		dirty:     map[string]bool{},
		pending:   map[string]pendingWrite{},
		blocked:   map[string]bool{},
		cleanup:   map[string]bool{},
		provider:  map[string]string{},
		started:   now,
		source:    "memory",
	}
}

// Begin checks settled usage against configured limits. It does not reserve
// a request or an estimated token count. Finish records the provider result.
// Release drops the lease when the call is not sent.
func (t *Tracker) Begin(model, component string, estTokens int64) (Lease, error) {
	if t == nil {
		return Lease{}, nil
	}
	_ = estTokens
	model = normalizeModel(model)
	if model == "" {
		model = "unknown"
	}
	if strings.TrimSpace(component) == "" {
		component = "unknown"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if err := t.allow(model, component, now); err != nil {
		return Lease{}, err
	}
	t.seq++
	h := &hold{model: model, component: component, at: now}
	t.holds[t.seq] = h
	return Lease{id: t.seq, model: model, component: component, at: now}, nil
}

// Finish records one sent attempt and drops its reservation.
// Token fields are the provider's numbers. The estimate is not added.
func (t *Tracker) Finish(lease Lease, act Actual) {
	if t == nil || lease.id == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.holds[lease.id]
	if !ok {
		return
	}
	delete(t.holds, lease.id)
	c := counts{Requests: 1, LatencyNs: act.Latency.Nanoseconds(), VoiceNs: act.Voice.Nanoseconds(), AudioBytes: act.AudioBytes}
	if act.Err {
		c.Errors = 1
	}
	if act.Input != nil {
		c.Input = *act.Input
	}
	if act.Output != nil {
		c.Output = *act.Output
	}
	if act.Thinking != nil {
		c.Thinking = *act.Thinking
	}
	if act.Unsplit != nil {
		c.Unsplit = *act.Unsplit
	}
	if act.Unsplit != nil || act.Input == nil || act.Output == nil {
		c.UnknownUsage = 1
	}
	t.addLocked(h.model, h.component, c, t.now())
	if model := normalizeModel(act.ProviderModel); model != "" {
		t.provider[h.model] = model
	}
}

// Release drops a reservation that was never sent. It does not count a request.
func (t *Tracker) Release(lease Lease) {
	if t == nil || lease.id == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.holds[lease.id]; !ok {
		return
	}
	delete(t.holds, lease.id)
}

func (t *Tracker) addLocked(model, component string, c counts, at time.Time) {
	day := t.ensureDay(model, at)
	day.All.add(c)
	comp := day.Components[component]
	comp.add(c)
	day.Components[component] = comp
	t.ensureMinute(model, at).Counts.add(c)
	t.ensureHour(model, at).Counts.add(c)
	t.dirty[t.dayKey(model, day.Day)] = true
	t.gen++
}

func (t *Tracker) allow(model, component string, now time.Time) error {
	lim := resolveLimit(model, t.cfg.Defaults, t.cfg.PerModel)
	day := t.ensureDay(model, now)
	min := t.ensureMinute(model, now)
	hour := t.ensureHour(model, now)
	minReset := min.Start.Add(time.Minute)
	hourReset := hour.Start.Add(time.Hour)
	nextDay := dayReset(now)
	if err := t.reject(model, component, "rpm", "minute", min.Counts.Requests, int64(lim.RPM), minReset, now); err != nil {
		return err
	}
	if err := t.reject(model, component, "tpm", "minute", min.Counts.capTokens(), lim.TPM, minReset, now); err != nil {
		return err
	}
	if err := t.reject(model, component, "rph", "hour", hour.Counts.Requests, int64(lim.RPH), hourReset, now); err != nil {
		return err
	}
	if err := t.reject(model, component, "tph", "hour", hour.Counts.capTokens(), lim.TPH, hourReset, now); err != nil {
		return err
	}
	if err := t.reject(model, component, "rpd", "day", day.All.Requests, int64(lim.RPD), nextDay, now); err != nil {
		return err
	}
	if err := t.reject(model, component, "tpd", "day", day.All.capTokens(), lim.TPD, nextDay, now); err != nil {
		return err
	}
	if lim.VoiceMin > 0 && component == ComponentVoice {
		used := day.All.VoiceNs
		cap := int64(lim.VoiceMin * float64(time.Minute))
		if used >= cap {
			return t.reject(model, component, "vpd", "day", used, cap, nextDay, now)
		}
	}
	if lim.CostPerDay > 0 {
		usd, status := quote(model, day.All)
		if status == "estimated" && usd >= lim.CostPerDay {
			return t.reject(model, component, "cpd", "day", int64(usd*1e6+0.5), int64(lim.CostPerDay*1e6+0.5), nextDay, now)
		}
	}
	return nil
}

func (t *Tracker) reject(model, component, code, window string, used, cap int64, reset, now time.Time) error {
	if cap <= 0 || used < cap {
		return nil
	}
	err := &CapError{Model: model, Limit: code, Window: window, Reset: reset, Used: used, Cap: cap}
	t.noteCap(now, component, err)
	return err
}

func (t *Tracker) holdsBetween(model string, start, end time.Time) int {
	n := 0
	for _, h := range t.holds {
		if h.model == model && !h.at.Before(start) && h.at.Before(end) {
			n++
		}
	}
	return n
}

func (t *Tracker) holdsDay(model string, now time.Time) int {
	day := now.UTC().Format("2006-01-02")
	n := 0
	for _, h := range t.holds {
		if h.model == model && h.at.UTC().Format("2006-01-02") == day {
			n++
		}
	}
	return n
}

func (t *Tracker) holdsFor(model string, now time.Time) (int, int64) {
	start := now.Truncate(time.Minute)
	var n int
	var tokens int64
	for _, h := range t.holds {
		if h.model == model && h.at.Truncate(time.Minute).Equal(start) {
			n++
			tokens += h.tokens
		}
	}
	return n, tokens
}

func (t *Tracker) noteCap(now time.Time, component string, err *CapError) {
	t.capped = append(t.capped, CapEvent{
		At: now, Model: err.Model, Limit: err.Limit, Window: err.Window, ResetAt: err.Reset, Used: err.Used, Cap: err.Cap,
	})
	if len(t.capped) > 50 {
		t.capped = t.capped[len(t.capped)-50:]
	}
	t.cfg.Log.Warn().Str("component", "usage").Str("caller", component).Str("model", err.Model).Str("limit", err.Limit).Time("resets_at", err.Reset).Msg("model cap reached")
}

func (t *Tracker) ensureDay(model string, now time.Time) *dayBucket {
	day := now.UTC().Format("2006-01-02")
	k := t.dayKey(model, day)
	b, ok := t.days[k]
	if ok {
		return b
	}
	b = &dayBucket{Model: model, Day: day, Components: map[string]counts{}}
	t.days[k] = b
	return b
}

func (t *Tracker) ensureMinute(model string, now time.Time) *minBucket {
	start := now.Truncate(time.Minute)
	b := t.minutes[model]
	if b == nil || !b.Start.Equal(start) {
		b = &minBucket{Start: start}
		t.minutes[model] = b
	}
	return b
}

func (t *Tracker) ensureHour(model string, now time.Time) *hourBucket {
	start := now.UTC().Truncate(time.Hour)
	b := t.hours[model]
	if b == nil || !b.Start.Equal(start) {
		b = &hourBucket{Start: start}
		t.hours[model] = b
	}
	return b
}

func (t *Tracker) dayKey(model, day string) string {
	return model + "\x00" + day
}

func (t *Tracker) now() time.Time {
	return t.cfg.Now().UTC()
}

func dayReset(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
}

func canonNamespace(ns string) string {
	ns = strings.TrimSpace(ns)
	if ns == "" {
		return "*"
	}
	return ns
}

func canonWorkspace(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return "global"
	}
	return ws
}

// Quote is the estimate for tests and the snapshot.
func quote(model string, c counts) (float64, string) {
	if c.Requests == 0 && c.capTokens() == 0 && c.VoiceNs == 0 {
		return 0, "none"
	}
	if c.UnknownUsage > 0 || c.Unsplit > 0 {
		return 0, "unknown"
	}
	price, ok := priceFor(model)
	if !ok {
		if c.Requests == 0 && c.capTokens() == 0 {
			return 0, "unknown"
		}
		return 0, "unknown"
	}
	var usd float64
	if c.Input > 0 && !price.InputKnown {
		return 0, "unknown"
	}
	if price.InputKnown {
		usd += float64(c.Input) / 1e6 * price.InputPer1M
	}
	out := c.Output
	if price.ThinkingIncluded {
		out += c.Thinking
	} else if c.Thinking > 0 {
		return 0, "unknown"
	}
	if out > 0 && !price.OutputKnown {
		return 0, "unknown"
	}
	if price.OutputKnown {
		usd += float64(out) / 1e6 * price.OutputPer1M
	}
	return usd, "estimated"
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
