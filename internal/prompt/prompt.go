// Package prompt loads the reflection system prompt from an X-Ray note and
// accepts it only when the full text matches the local registry.
package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/xray"
)

const (
	// Type is the memory note type of a system prompt.
	Type = "prompt"
	// Workspace is the workspace attribute of a shared prompt note.
	Workspace = "global"
	// DefaultKey is the flag value whose memory_key is prompt:reflection-system-prompt.
	DefaultKey = "reflection-system-prompt"
)

// Status is the result of one prompt load. A pass may call the provider
// only for StatusOK.
type Status string

const (
	StatusOK         Status = "ok"
	StatusMissing    Status = "missing"
	StatusUntrusted  Status = "untrusted"
	StatusAmbiguous  Status = "ambiguous"
	StatusOutage     Status = "outage"
	StatusUnverified Status = "unverified"
)

var (
	// ErrMissing means a complete lookup found no note with this memory key.
	ErrMissing = errors.New("reflection prompt is missing")
	// ErrUntrusted means the note's map, type, workspace, or full text is not acceptable.
	ErrUntrusted = errors.New("reflection prompt is untrusted")
	// ErrAmbiguous means more than one note has this memory key.
	ErrAmbiguous = errors.New("reflection prompt is ambiguous")
	// ErrOutage means the lookup did not complete.
	ErrOutage = errors.New("reflection prompt lookup failed")
	// ErrUnverified means the full text is not in the local registry.
	ErrUnverified = errors.New("reflection prompt is not in the local registry")
)

// MemoryKey is the exact memory_key attribute for a prompt name.
func MemoryKey(key string) string {
	return "prompt:" + strings.TrimSpace(key)
}

// Note is the full text of one memory node. Preview text is not a field.
type Note struct {
	QN    string
	Text  string
	Attrs map[string]string
}

// Store is the X-Ray surface used to find and seed a prompt.
// RememberPrompt must not forget or retry.
type Store interface {
	FindPromptNotes(ctx context.Context, memoryKey string) (notes []Note, incomplete bool, err error)
	RememberPrompt(ctx context.Context, text, title string, attrs map[string]string) (qn string, err error)
}

// Loaded is one verified prompt, or a failed status with empty text.
type Loaded struct {
	Status  Status
	Text    string
	Version string
	Hash    string
	Source  string
	Map     string
	Key     string
}

// Options configures a Loader. Now is the cache clock.
// Match selects the registry entry. Nil uses the reflection registry.
type Options struct {
	Store Store
	Map   string
	Key   string
	TTL   time.Duration
	Now   func() time.Time
	Log   zerolog.Logger
	Match func(string) (Approval, bool)
}

// Loader caches one verified prompt until TTL. An expired cache is not used
// when the next read fails.
type Loader struct {
	store     Store
	memoryMap string
	key       string
	ttl       time.Duration
	now       func() time.Time
	log       zerolog.Logger
	match     func(string) (Approval, bool)

	mu     sync.Mutex
	cached Loaded
	at     time.Time
}

// New returns a loader. An empty key uses DefaultKey.
func New(opts Options) *Loader {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	key := strings.TrimSpace(opts.Key)
	if key == "" {
		key = DefaultKey
	}
	match := opts.Match
	if match == nil {
		match = MatchApproved
	}
	return &Loader{
		store:     opts.Store,
		memoryMap: strings.TrimSpace(opts.Map),
		key:       key,
		ttl:       opts.TTL,
		now:       now,
		log:       opts.Log,
		match:     match,
	}
}

// Load returns the verified prompt. A cached copy younger than TTL is reused.
// After the TTL, a failed read returns that failure and does not return the
// expired copy.
func (p *Loader) Load(ctx context.Context) (Loaded, error) {
	if p == nil {
		return Loaded{Status: StatusOutage}, fmt.Errorf("%w: loader is not configured", ErrOutage)
	}
	now := p.now()
	p.mu.Lock()
	if p.cached.Status == StatusOK && p.ttl > 0 && now.Sub(p.at) < p.ttl {
		cached := p.cached
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()
	loaded, err := p.fetch(ctx)
	if loaded.Status != StatusOK {
		return loaded, err
	}
	p.mu.Lock()
	p.cached = loaded
	p.at = now
	p.mu.Unlock()
	return loaded, nil
}

// SeedResult is the outcome of one seed attempt.
type SeedResult struct {
	Wrote  bool
	Loaded Loaded
}

// Seed writes the approved file once, and only when a complete lookup found
// no note with this memory key. An existing note is left in place, including
// a note whose text is not approved. The write is one attempt.
func (p *Loader) Seed(ctx context.Context, path string) (SeedResult, error) {
	if p == nil {
		return SeedResult{}, fmt.Errorf("%w: loader is not configured", ErrOutage)
	}
	text, approved, err := p.readApproved(path)
	if err != nil {
		return SeedResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	loaded, err := p.fetch(ctx)
	if err != nil && loaded.Status == StatusOutage {
		return SeedResult{Loaded: loaded}, err
	}
	if loaded.Status != StatusMissing {
		p.log.Info().Str("component", "prompt").Str("prompt_status", string(loaded.Status)).Str("prompt_key", MemoryKey(p.key)).Msg("prompt seed skipped")
		return SeedResult{Wrote: false, Loaded: loaded}, nil
	}
	attrs := map[string]string{
		"type":           Type,
		"workspace":      Workspace,
		"memory_key":     MemoryKey(p.key),
		"source":         "seed",
		"prompt_version": approved.Version,
		"prompt_hash":    approved.SHA256,
	}
	if _, err := p.store.RememberPrompt(ctx, text, "system prompt "+p.key, attrs); err != nil {
		return SeedResult{}, err
	}
	again, ferr := p.fetch(ctx)
	if ferr != nil || again.Status != StatusOK || again.Hash != approved.SHA256 {
		return SeedResult{Wrote: true, Loaded: again}, fmt.Errorf("%w: seed read-back status %s", ErrUnverified, again.Status)
	}
	p.cached = again
	p.at = p.now()
	return SeedResult{Wrote: true, Loaded: again}, nil
}

func (p *Loader) readApproved(path string) (string, Approval, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", Approval{}, fmt.Errorf("%w: seed path is empty", ErrUnverified)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", Approval{}, fmt.Errorf("reflection prompt seed: %w", err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "", Approval{}, fmt.Errorf("%w: seed file is empty", ErrUnverified)
	}
	match := MatchApproved
	if p != nil && p.match != nil {
		match = p.match
	}
	approved, ok := match(text)
	if !ok {
		return "", Approval{}, fmt.Errorf("%w: seed file sha256 %s", ErrUnverified, Hash(text))
	}
	return text, approved, nil
}

func (p *Loader) fetch(ctx context.Context) (Loaded, error) {
	key := MemoryKey(p.key)
	base := Loaded{Status: StatusOutage, Map: p.memoryMap, Key: key}
	if p.store == nil || p.memoryMap == "" {
		return base, fmt.Errorf("%w: x-ray memory is not configured", ErrOutage)
	}
	notes, incomplete, err := p.store.FindPromptNotes(ctx, key)
	if err != nil {
		return base, fmt.Errorf("%w: %w", ErrOutage, err)
	}
	exact := make([]Note, 0, len(notes))
	for _, note := range notes {
		if !strings.HasPrefix(note.QN, p.memoryMap+"//") {
			continue
		}
		if note.Attrs["memory_key"] != key {
			continue
		}
		exact = append(exact, note)
	}
	if len(exact) == 0 {
		if incomplete {
			return base, fmt.Errorf("%w: prompt lookup page is full", ErrOutage)
		}
		return Loaded{Status: StatusMissing, Map: p.memoryMap, Key: key}, fmt.Errorf("%w", ErrMissing)
	}
	if len(exact) > 1 || incomplete {
		return Loaded{Status: StatusAmbiguous, Map: p.memoryMap, Key: key}, fmt.Errorf("%w", ErrAmbiguous)
	}
	note := exact[0]
	if note.Attrs["type"] != Type || note.Attrs["workspace"] != Workspace {
		return Loaded{Status: StatusUntrusted, Map: p.memoryMap, Key: key, Source: note.QN}, fmt.Errorf("%w: type or workspace", ErrUntrusted)
	}
	text := note.Text
	if strings.TrimSpace(text) == "" || truncated(text) {
		return Loaded{Status: StatusUntrusted, Map: p.memoryMap, Key: key, Source: note.QN}, fmt.Errorf("%w: full text unavailable", ErrUntrusted)
	}
	approved, ok := p.match(text)
	if !ok {
		return Loaded{Status: StatusUnverified, Map: p.memoryMap, Key: key, Source: note.QN}, fmt.Errorf("%w: full-text sha256 %s", ErrUnverified, Hash(text))
	}
	return Loaded{
		Status:  StatusOK,
		Text:    text,
		Version: approved.Version,
		Hash:    approved.SHA256,
		Source:  note.QN,
		Map:     p.memoryMap,
		Key:     key,
	}, nil
}

func truncated(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasSuffix(text, "…") || strings.HasSuffix(text, "...")
}

// XRay adapts the learning X-Ray client. RememberPrompt formats attributes
// and does not read a stored prompt_hash back.
type XRay struct {
	Client *xray.Client
}

// FindPromptNotes implements Store.
func (s XRay) FindPromptNotes(ctx context.Context, memoryKey string) ([]Note, bool, error) {
	if s.Client == nil {
		return nil, false, errors.New("x-ray client is not configured")
	}
	notes, incomplete, err := s.Client.FindPromptNotes(ctx, memoryKey)
	if err != nil {
		return nil, incomplete, err
	}
	out := make([]Note, 0, len(notes))
	for _, note := range notes {
		out = append(out, Note{QN: note.QN, Text: note.Text, Attrs: note.Attrs})
	}
	return out, incomplete, nil
}

// RememberPrompt implements Store.
func (s XRay) RememberPrompt(ctx context.Context, text, title string, attrs map[string]string) (string, error) {
	if s.Client == nil {
		return "", errors.New("x-ray client is not configured")
	}
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	sortStrings(keys)
	pairs := make([][2]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, [2]string{key, attrs[key]})
	}
	encoded, err := xray.FormatAttrs(pairs)
	if err != nil {
		return "", err
	}
	got, err := s.Client.RememberPrompt(ctx, text, title, encoded)
	if err != nil {
		return "", err
	}
	return got.QN, nil
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
