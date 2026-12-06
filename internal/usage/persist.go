package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Memory is the add-only x-ray surface. Remember does not forget or replace.
type Memory interface {
	SearchUsage(ctx context.Context, limit int) (notes []Note, complete bool, err error)
	RememberUsage(ctx context.Context, text, title, attrs string) error
}

// Note is one stored snapshot. Text is the canonical JSON body.
type Note struct {
	Text  string
	Attrs map[string]string
}

type pendingWrite struct {
	Version int
	Hash    string
	Gen     uint64
}

type snapBody struct {
	Schema     int                `json:"schema"`
	Namespace  string             `json:"namespace"`
	Workspace  string             `json:"workspace"`
	Model      string             `json:"model"`
	Day        string             `json:"day"`
	Version    int                `json:"version"`
	Writer     string             `json:"writer,omitempty"`
	Components map[string]countsJ `json:"components"`
}

type countsJ struct {
	Requests     int64 `json:"requests"`
	Errors       int64 `json:"errors"`
	Input        int64 `json:"input_tokens"`
	Output       int64 `json:"output_tokens"`
	Thinking     int64 `json:"thinking_tokens"`
	Unsplit      int64 `json:"unsplit_tokens,omitempty"`
	UnknownUsage int64 `json:"unknown_usage,omitempty"`
	VoiceNs      int64 `json:"voice_ns,omitempty"`
	AudioBytes   int64 `json:"audio_bytes,omitempty"`
	LatencyNs    int64 `json:"latency_ns,omitempty"`
}

func (c counts) export() countsJ {
	return countsJ{
		Requests: c.Requests, Errors: c.Errors, Input: c.Input, Output: c.Output, Thinking: c.Thinking,
		Unsplit: c.Unsplit, UnknownUsage: c.UnknownUsage, VoiceNs: c.VoiceNs, AudioBytes: c.AudioBytes, LatencyNs: c.LatencyNs,
	}
}

func (c countsJ) counts() counts {
	return counts{
		Requests: c.Requests, Errors: c.Errors, Input: c.Input, Output: c.Output, Thinking: c.Thinking,
		Unsplit: c.Unsplit, UnknownUsage: c.UnknownUsage, VoiceNs: c.VoiceNs, AudioBytes: c.AudioBytes, LatencyNs: c.LatencyNs,
	}
}

// SetMemory attaches the x-ray store. A nil store keeps counts in memory.
func (t *Tracker) SetMemory(m Memory) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.cfg.Memory = m
	t.mu.Unlock()
}

// Load selects the latest validated snapshot for each key in this namespace
// and workspace. Older versions are not added. An ambiguous version is not loaded.
func (t *Tracker) Load(ctx context.Context) error {
	if t == nil || t.cfg.Memory == nil {
		return nil
	}
	notes, complete, err := t.cfg.Memory.SearchUsage(ctx, searchLimit)
	if err != nil {
		t.mu.Lock()
		t.loadErr = "usage load failed"
		t.source = "memory"
		t.mu.Unlock()
		t.cfg.Log.Warn().Str("component", "usage").Str("err", err.Error()).Msg("usage load failed; counting in memory")
		return err
	}
	if !complete {
		t.mu.Lock()
		t.loadErr = "usage search page is full"
		t.source = "memory"
		t.mu.Unlock()
		return errors.New("usage search page is full")
	}
	chosen, ambiguous := selectSnapshots(notes, t.cfg.Namespace, t.cfg.Workspace)
	t.mu.Lock()
	defer t.mu.Unlock()
	loaded := 0
	for key, body := range chosen {
		if t.blocked[key] {
			continue
		}
		t.install(body)
		loaded++
	}
	for key := range ambiguous {
		t.blocked[key] = true
		t.source = "ambiguous"
	}
	if t.source != "ambiguous" {
		if loaded > 0 {
			t.source = "xray"
		} else {
			t.source = "memory"
		}
	}
	t.loadedAt = t.now()
	t.loadErr = ""
	t.cfg.Log.Info().Str("component", "usage").Int("buckets", loaded).Int("ambiguous", len(ambiguous)).Str("namespace", t.cfg.Namespace).Str("workspace", t.cfg.Workspace).Msg("loaded usage snapshots")
	return nil
}

func (t *Tracker) install(body snapBody) {
	k := t.dayKey(body.Model, body.Day)
	day := &dayBucket{Model: body.Model, Day: body.Day, Components: map[string]counts{}}
	for name, c := range body.Components {
		comp := c.counts()
		day.Components[name] = comp
		day.All.add(comp)
	}
	t.days[k] = day
	t.committed[k] = body.Version
	delete(t.dirty, k)
}

// Flush writes one new version for each dirty day. It does not forget the previous note.
// A timeout is reconciled by hash on the next flush and is not written again blindly.
func (t *Tracker) Flush(ctx context.Context) error {
	if t == nil || t.cfg.Memory == nil {
		return nil
	}
	keys := t.dirtyKeys()
	var first error
	for _, key := range keys {
		if err := t.flushKey(ctx, key); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Start flushes about once a minute and once more when ctx is cancelled.
func (t *Tracker) Start(ctx context.Context) {
	if t == nil {
		return
	}
	every := t.cfg.FlushEvery
	if every <= 0 {
		every = defaultFlush
	}
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				fctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_ = t.Flush(fctx)
				cancel()
				return
			case <-tick.C:
				fctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				_ = t.Flush(fctx)
				cancel()
			}
		}
	}()
}

func (t *Tracker) dirtyKeys() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var keys []string
	seen := map[string]bool{}
	for k, d := range t.dirty {
		if d {
			seen[k] = true
		}
	}
	for k := range t.pending {
		seen[k] = true
	}
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (t *Tracker) flushKey(ctx context.Context, key string) error {
	t.mu.Lock()
	if t.blocked[key] {
		t.mu.Unlock()
		return nil
	}
	pending, hasPending := t.pending[key]
	t.mu.Unlock()
	if hasPending && pending.Hash != "" {
		found, err := t.reconcile(ctx, pending)
		if err != nil {
			return err
		}
		if found {
			t.mu.Lock()
			still := t.dirty[key]
			t.mu.Unlock()
			if !still {
				return nil
			}
		}
	}
	t.mu.Lock()
	if t.blocked[key] || !t.dirty[key] {
		t.mu.Unlock()
		return nil
	}
	body, raw, hash, gen, err := t.encode(key)
	if err != nil {
		t.mu.Unlock()
		return err
	}
	if body.Version <= t.committed[key] {
		t.mu.Unlock()
		return nil
	}
	t.pending[key] = pendingWrite{Version: body.Version, Hash: hash, Gen: gen}
	t.mu.Unlock()

	attrs, err := formatAttrs(body, hash)
	if err != nil {
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
		return err
	}
	title := body.Model + " " + body.Day
	err = t.cfg.Memory.RememberUsage(ctx, string(raw), title, attrs)
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		if uncertainErr(err) {
			t.flushErr = "usage flush outcome unknown"
			t.cfg.Log.Warn().Str("component", "usage").Str("model", body.Model).Str("day", body.Day).Msg("usage flush outcome unknown; will reconcile")
			return err
		}
		delete(t.pending, key)
		t.flushErr = "usage flush failed"
		t.cfg.Log.Warn().Str("component", "usage").Str("model", body.Model).Str("day", body.Day).Msg("usage flush failed; will retry")
		return err
	}
	delete(t.pending, key)
	if body.Version > t.committed[key] {
		t.committed[key] = body.Version
	}
	if t.gen == gen {
		delete(t.dirty, key)
	}
	t.flushedAt = t.now()
	t.flushErr = ""
	if t.source != "ambiguous" {
		t.source = "xray"
	}
	return nil
}

func (t *Tracker) reconcile(ctx context.Context, want pendingWrite) (bool, error) {
	notes, complete, err := t.cfg.Memory.SearchUsage(ctx, searchLimit)
	if err != nil || !complete {
		if err == nil {
			err = errors.New("usage search page is full")
		}
		t.mu.Lock()
		t.flushErr = "usage reconcile failed"
		t.mu.Unlock()
		return false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, note := range notes {
		body, hash, ok := validateNote(note)
		if !ok || hash != want.Hash || body.Version != want.Version {
			continue
		}
		if body.Namespace != t.cfg.Namespace || body.Workspace != t.cfg.Workspace {
			continue
		}
		key := t.dayKey(body.Model, body.Day)
		if body.Version > t.committed[key] {
			t.committed[key] = body.Version
		}
		delete(t.pending, key)
		if t.gen == want.Gen {
			delete(t.dirty, key)
		}
		t.flushErr = ""
		t.cfg.Log.Info().Str("component", "usage").Str("model", body.Model).Int("version", body.Version).Msg("usage flush reconciled")
		return true, nil
	}
	// The write did not land. A later encode may use the same next version.
	for key, pending := range t.pending {
		if pending == want {
			delete(t.pending, key)
		}
	}
	return false, nil
}

func (t *Tracker) encode(key string) (snapBody, []byte, string, uint64, error) {
	model, day, ok := strings.Cut(key, "\x00")
	if !ok {
		return snapBody{}, nil, "", 0, errors.New("usage key is invalid")
	}
	b := t.days[key]
	if b == nil {
		delete(t.dirty, key)
		return snapBody{}, nil, "", 0, errors.New("usage bucket is missing")
	}
	comps := map[string]countsJ{}
	for name, c := range b.Components {
		comps[name] = c.export()
	}
	body := snapBody{
		Schema: 1, Namespace: t.cfg.Namespace, Workspace: t.cfg.Workspace,
		Model: model, Day: day, Version: t.committed[key] + 1, Writer: t.cfg.Writer,
		Components: comps,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return snapBody{}, nil, "", 0, err
	}
	sum := sha256.Sum256(raw)
	return body, raw, hex.EncodeToString(sum[:]), t.gen, nil
}

const searchLimit = 50

func selectSnapshots(notes []Note, namespace, workspace string) (map[string]snapBody, map[string]bool) {
	type hit struct {
		body snapBody
		hash string
	}
	byKey := map[string][]hit{}
	for _, note := range notes {
		body, hash, ok := validateNote(note)
		if !ok || body.Namespace != namespace || body.Workspace != workspace {
			continue
		}
		key := body.Model + "\x00" + body.Day
		byKey[key] = append(byKey[key], hit{body: body, hash: hash})
	}
	chosen := map[string]snapBody{}
	ambiguous := map[string]bool{}
	for key, hits := range byKey {
		best := -1
		var winner snapBody
		versions := map[int]string{}
		bad := false
		for _, hit := range hits {
			if prev, ok := versions[hit.body.Version]; ok && prev != hit.hash {
				bad = true
				break
			}
			versions[hit.body.Version] = hit.hash
			if hit.body.Version > best {
				best = hit.body.Version
				winner = hit.body
			}
		}
		if bad {
			ambiguous[key] = true
			continue
		}
		chosen[key] = winner
	}
	return chosen, ambiguous
}

func validateNote(note Note) (snapBody, string, bool) {
	text := strings.TrimSpace(note.Text)
	if text == "" || note.Attrs["type"] != "usage" {
		return snapBody{}, "", false
	}
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:])
	if note.Attrs["usage_hash"] != hash {
		return snapBody{}, "", false
	}
	var body snapBody
	if json.Unmarshal([]byte(text), &body) != nil || body.Schema != 1 {
		return snapBody{}, "", false
	}
	if body.Namespace == "" || body.Workspace == "" || body.Model == "" || body.Day == "" || body.Version < 1 {
		return snapBody{}, "", false
	}
	ver, err := strconv.Atoi(note.Attrs["usage_version"])
	if err != nil || ver != body.Version {
		return snapBody{}, "", false
	}
	if note.Attrs["namespace"] != body.Namespace || note.Attrs["workspace"] != body.Workspace || note.Attrs["model"] != body.Model || note.Attrs["day"] != body.Day {
		return snapBody{}, "", false
	}
	wantKey := "usage:" + body.Namespace + ":" + body.Workspace + ":" + body.Model + ":" + body.Day
	if note.Attrs["usage_key"] != wantKey {
		return snapBody{}, "", false
	}
	return body, hash, true
}

func formatAttrs(body snapBody, hash string) (string, error) {
	key := "usage:" + body.Namespace + ":" + body.Workspace + ":" + body.Model + ":" + body.Day
	pairs := [][2]string{
		{"type", "usage"},
		{"namespace", body.Namespace},
		{"workspace", body.Workspace},
		{"model", body.Model},
		{"day", body.Day},
		{"usage_key", key},
		{"usage_version", strconv.Itoa(body.Version)},
		{"usage_hash", hash},
		{"memory_key", key + ":v" + strconv.Itoa(body.Version)},
	}
	if body.Writer != "" {
		pairs = append(pairs, [2]string{"writer", body.Writer})
	}
	return joinAttrs(pairs)
}

func joinAttrs(pairs [][2]string) (string, error) {
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if strings.ContainsAny(pair[0], "=,") || strings.ContainsAny(pair[1], "=,") || pair[0] == "" || pair[1] == "" {
			return "", errors.New("usage attribute is empty or contains '=' or ','")
		}
		parts = append(parts, pair[0]+"="+pair[1])
	}
	return strings.Join(parts, ","), nil
}

func uncertainErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline")
}
