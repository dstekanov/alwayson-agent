package usage

import (
	"time"
)

// Snapshot is the /api/usage and get_usage payload.
// Costs are estimates from PriceTable. They are not an invoice.
type Snapshot struct {
	Note        string      `json:"note"`
	PriceTable  string      `json:"price_table"`
	Namespace   string      `json:"namespace"`
	Workspace   string      `json:"workspace"`
	Source      string      `json:"source"`
	FreshAt     string      `json:"fresh_at,omitempty"`
	LoadError   string      `json:"load_error,omitempty"`
	FlushError  string      `json:"flush_error,omitempty"`
	StartedAt   string      `json:"started_at"`
	Now         string      `json:"now"`
	Models      []ModelSnap `json:"models"`
	Capped      []CapEvent  `json:"capped"`
	Limitations []string    `json:"limitations"`
}

// ModelSnap is one requested model for the current UTC day.
type ModelSnap struct {
	Model         string             `json:"model"`
	ProviderModel string             `json:"provider_model,omitempty"`
	Day           string             `json:"day"`
	Requests      int64              `json:"requests"`
	Errors        int64              `json:"errors"`
	Input         int64              `json:"input_tokens"`
	Output        int64              `json:"output_tokens"`
	Thinking      int64              `json:"thinking_tokens"`
	Unsplit       int64              `json:"unsplit_tokens,omitempty"`
	UnknownUsage  int64              `json:"unknown_usage"`
	VoiceSeconds  float64            `json:"voice_seconds"`
	AudioBytes    int64              `json:"audio_bytes,omitempty"`
	LatencyMSAvg  int64              `json:"latency_ms_avg"`
	CostStatus    string             `json:"cost_status"`
	CostUSD       *float64           `json:"cost_usd,omitempty"`
	Price         PriceSnap          `json:"price"`
	Caps          map[string]CapSnap `json:"caps"`
	Components    []ComponentSnap    `json:"components"`
	Version       int                `json:"persisted_version,omitempty"`
	Persist       string             `json:"persist,omitempty"`
}

// PriceSnap describes the rate used for the estimate.
type PriceSnap struct {
	Known       bool    `json:"known"`
	InputPer1M  float64 `json:"input_per_1m,omitempty"`
	OutputPer1M float64 `json:"output_per_1m,omitempty"`
	Thinking    string  `json:"thinking,omitempty"`
	Through     string  `json:"through,omitempty"`
}

// CapSnap is one local window. Limit 0 means unlimited.
type CapSnap struct {
	Limit   int64  `json:"limit"`
	Used    int64  `json:"used"`
	ResetAt string `json:"reset_at"`
	Blocked bool   `json:"blocked"`
}

// ComponentSnap is one caller's settled counts for the day.
type ComponentSnap struct {
	Component    string  `json:"component"`
	Requests     int64   `json:"requests"`
	Errors       int64   `json:"errors"`
	Input        int64   `json:"input_tokens"`
	Output       int64   `json:"output_tokens"`
	Thinking     int64   `json:"thinking_tokens"`
	UnknownUsage int64   `json:"unknown_usage"`
	VoiceSeconds float64 `json:"voice_seconds"`
	AudioBytes   int64   `json:"audio_bytes,omitempty"`
}

// Snapshot returns the settled counters and the cap state.
func (t *Tracker) Snapshot() Snapshot {
	if t == nil {
		return Snapshot{
			Note:       "usage tracking is not configured",
			PriceTable: PriceTable,
			Source:     "unavailable",
			Models:     []ModelSnap{},
			Capped:     []CapEvent{},
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	names := map[string]bool{}
	for k, b := range t.days {
		if b.Day == now.Format("2006-01-02") {
			names[b.Model] = true
		}
		_ = k
	}
	for model := range t.cfg.PerModel {
		names[model] = true
	}
	fresh := t.flushedAt
	if t.loadedAt.After(fresh) {
		fresh = t.loadedAt
	}
	out := Snapshot{
		Note:        "Costs are estimates from price table " + PriceTable + ". They are not an invoice and not the provider quota. With no --model-limit the baseline is rpm 20, rph 200, rpd 500, tpm 200000, tph 1000000, tpd 2000000, vpd 30, cpd unlimited. 0 on a field is unlimited. Token caps count settled usage; output is known only after the call.",
		PriceTable:  PriceTable,
		Namespace:   t.cfg.Namespace,
		Workspace:   t.cfg.Workspace,
		Source:      t.source,
		LoadError:   t.loadErr,
		FlushError:  t.flushErr,
		StartedAt:   t.started.Format(time.RFC3339),
		Now:         now.Format(time.RFC3339),
		Models:      []ModelSnap{},
		Capped:      append([]CapEvent(nil), t.capped...),
		Limitations: limitations(),
	}
	if !fresh.IsZero() {
		out.FreshAt = fresh.Format(time.RFC3339)
	}
	for _, name := range sortedKeys(names) {
		out.Models = append(out.Models, t.modelSnap(name, now))
	}
	return out
}

func (t *Tracker) modelSnap(model string, now time.Time) ModelSnap {
	day := t.ensureDay(model, now)
	min := t.ensureMinute(model, now)
	hour := t.ensureHour(model, now)
	lim := resolveLimit(model, t.cfg.Defaults, t.cfg.PerModel)
	usd, status := quote(model, day.All)
	price, known := priceFor(model)
	snap := ModelSnap{
		Model: model, ProviderModel: t.provider[model], Day: day.Day,
		Requests: day.All.Requests, Errors: day.All.Errors,
		Input: day.All.Input, Output: day.All.Output, Thinking: day.All.Thinking,
		Unsplit: day.All.Unsplit, UnknownUsage: day.All.UnknownUsage,
		VoiceSeconds: float64(day.All.VoiceNs) / float64(time.Second),
		AudioBytes:   day.All.AudioBytes,
		LatencyMSAvg: avgMS(day.All),
		CostStatus:   status,
		Price: PriceSnap{
			Known: known, InputPer1M: price.InputPer1M, OutputPer1M: price.OutputPer1M, Through: price.Through,
		},
		Caps:    map[string]CapSnap{},
		Version: t.committed[t.dayKey(model, day.Day)],
	}
	if price.ThinkingIncluded {
		snap.Price.Thinking = "included_in_output"
	} else if known {
		snap.Price.Thinking = "not_priced"
	}
	if status == "estimated" {
		v := usd
		snap.CostUSD = &v
	}
	key := t.dayKey(model, day.Day)
	switch {
	case t.blocked[key]:
		snap.Persist = "ambiguous"
	case t.cleanup[key]:
		snap.Persist = "cleanup-pending"
	case t.dirty[key]:
		snap.Persist = "dirty"
	case snap.Version > 0:
		snap.Persist = "stored"
	default:
		snap.Persist = "memory"
	}
	holds, holdTk := t.holdsFor(model, now)
	hourHolds := t.holdsBetween(model, hour.Start, hour.Start.Add(time.Hour))
	minReset := min.Start.Add(time.Minute).Format(time.RFC3339)
	hourReset := hour.Start.Add(time.Hour).Format(time.RFC3339)
	nextDay := dayReset(now).Format(time.RFC3339)
	snap.Caps["rpm"] = capSnap(int64(lim.RPM), min.Counts.Requests+int64(holds), minReset)
	snap.Caps["tpm"] = capSnap(lim.TPM, min.Counts.capTokens()+holdTk, minReset)
	snap.Caps["rph"] = capSnap(int64(lim.RPH), hour.Counts.Requests+int64(hourHolds), hourReset)
	snap.Caps["tph"] = capSnap(lim.TPH, hour.Counts.capTokens(), hourReset)
	snap.Caps["rpd"] = capSnap(int64(lim.RPD), day.All.Requests+int64(t.holdsDay(model, now)), nextDay)
	snap.Caps["tpd"] = capSnap(lim.TPD, day.All.capTokens(), nextDay)
	snap.Caps["vpd"] = capSnap(int64(lim.VoiceMin*float64(time.Minute)), day.All.VoiceNs, nextDay)
	if lim.CostPerDay > 0 && status == "estimated" {
		snap.Caps["cpd"] = capSnap(int64(lim.CostPerDay*1e6+0.5), int64(usd*1e6+0.5), nextDay)
	} else {
		snap.Caps["cpd"] = CapSnap{Limit: int64(lim.CostPerDay * 1e6), ResetAt: nextDay}
	}
	var comps []string
	for name := range day.Components {
		comps = append(comps, name)
	}
	for _, name := range sortedKeys(toSet(comps)) {
		c := day.Components[name]
		snap.Components = append(snap.Components, ComponentSnap{
			Component: name, Requests: c.Requests, Errors: c.Errors,
			Input: c.Input, Output: c.Output, Thinking: c.Thinking,
			UnknownUsage: c.UnknownUsage,
			VoiceSeconds: float64(c.VoiceNs) / float64(time.Second),
			AudioBytes:   c.AudioBytes,
		})
	}
	return snap
}

func capSnap(limit, used int64, reset string) CapSnap {
	return CapSnap{Limit: limit, Used: used, ResetAt: reset, Blocked: limit > 0 && used >= limit}
}

func avgMS(c counts) int64 {
	if c.Requests <= 0 || c.LatencyNs <= 0 {
		return 0
	}
	return (c.LatencyNs / c.Requests) / int64(time.Millisecond)
}

func toSet(keys []string) map[string]bool {
	out := map[string]bool{}
	for _, k := range keys {
		out[k] = true
	}
	return out
}

func limitations() []string {
	return []string{
		"One writer per usage key. A note with a different writer is not deleted and blocks a new write for that key.",
		"A crash before a flush drops the counts since the last stored version. A crash after remember succeeds is recovered by the note hash.",
		"Minute and hour windows are process memory and reset on restart. The UTC day counters are reloaded.",
		"Token caps use settled totals. Output tokens are known only after the call, so that call can finish above the cap.",
		"A usage search that does not report a complete selected set is not treated as the whole set. Older notes stay.",
		"Usage notes are counters. They are not evidence and their text is not sent to a model.",
	}
}
