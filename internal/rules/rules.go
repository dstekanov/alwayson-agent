// Package rules is the operator-owned temporary ingest gate.
//
// Rules are off unless the process is started with them. A model submission
// cannot add one. A rule never matches a critical event, an unknown service,
// or another workspace. Suppress and downgrade skip opening an issue. They
// do not delete the observed event.
package rules

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/controller"
)

const (
	ActionSuppress  = "suppress"
	ActionDowngrade = "downgrade"
	StatusActive    = "active"
	StatusExpired   = "expired"
	StatusRevoked   = "revoked"
	StatusExhausted = "exhausted"
)

// Match is a conjunction. Every set field must match. A glob is rejected.
type Match struct {
	EventReason string
	Namespace   string
	Kind        string
	NamePrefix  string
	Service     string
	Message     string
}

func (m Match) empty() bool {
	return m.EventReason == "" && m.Namespace == "" && m.Kind == "" && m.NamePrefix == "" && m.Service == "" && m.Message == ""
}

// Rule is one temporary gate.
type Rule struct {
	ID        string
	Workspace string
	Action    string
	Match     Match
	Reason    string
	Source    string
	Evidence  string
	Created   time.Time
	Expires   time.Time
	MaxHits   int
	Hits      int
	Status    string
}

// Audit is one time the gate matched or refused.
type Audit struct {
	At        time.Time
	RuleID    string
	Action    string
	Workspace string
	Event     string
	Result    string
}

// Store is bounded and process-local. A new store is empty after restart.
type Store struct {
	mu     sync.Mutex
	rules  []Rule
	audit  []Audit
	seq    int
	max    int
	maxTTL time.Duration
	now    func() time.Time
}

// New returns a store. max and maxTTL are capped.
func New(max int, maxTTL time.Duration, now func() time.Time) *Store {
	if max <= 0 || max > 20 {
		max = 20
	}
	if maxTTL <= 0 || maxTTL > 6*time.Hour {
		maxTTL = time.Hour
	}
	if now == nil {
		now = time.Now
	}
	return &Store{max: max, maxTTL: maxTTL, now: now}
}

// Add stores an operator rule. A duplicate match and action returns the existing rule.
// The same match with another action is a conflict.
func (s *Store) Add(r Rule, ttl time.Duration) (Rule, error) {
	if s == nil {
		return Rule{}, fmt.Errorf("rules are not configured")
	}
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	if r.Action != ActionSuppress && r.Action != ActionDowngrade {
		return Rule{}, fmt.Errorf("invalid rule action %q", r.Action)
	}
	if strings.TrimSpace(r.Workspace) == "" {
		return Rule{}, fmt.Errorf("rule workspace is required")
	}
	if err := validateMatch(r.Match); err != nil {
		return Rule{}, err
	}
	if strings.TrimSpace(r.Reason) == "" {
		return Rule{}, fmt.Errorf("rule reason is required")
	}
	if ttl <= 0 {
		return Rule{}, fmt.Errorf("rule ttl must be positive")
	}
	if ttl > s.maxTTL {
		ttl = s.maxTTL
	}
	if r.MaxHits <= 0 {
		r.MaxHits = 100
	}
	if r.MaxHits > 1000 {
		r.MaxHits = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.markLocked(now)
	for _, have := range s.rules {
		if have.Status != StatusActive || have.Workspace != r.Workspace || !sameMatch(have.Match, r.Match) {
			continue
		}
		if have.Action != r.Action {
			return Rule{}, fmt.Errorf("rule conflicts with %s", have.ID)
		}
		return have, nil
	}
	active := 0
	for _, have := range s.rules {
		if have.Status == StatusActive {
			active++
		}
	}
	if active >= s.max {
		return Rule{}, fmt.Errorf("too many active rules")
	}
	s.seq++
	r.ID = fmt.Sprintf("rule-%d", s.seq)
	r.Created = now
	r.Expires = now.Add(ttl)
	r.Hits = 0
	r.Status = StatusActive
	r.Source = first(r.Source, "operator")
	s.rules = append(s.rules, r)
	s.addAuditLocked(Audit{At: now, RuleID: r.ID, Action: r.Action, Workspace: r.Workspace, Result: "added"})
	return r, nil
}

// Revoke ends one rule owned by this workspace.
func (s *Store) Revoke(workspace, id string) error {
	if s == nil {
		return fmt.Errorf("rules are not configured")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for i := range s.rules {
		if s.rules[i].ID != id {
			continue
		}
		if s.rules[i].Workspace != workspace {
			return fmt.Errorf("rule is outside this workspace")
		}
		s.rules[i].Status = StatusRevoked
		s.rules[i].Expires = now
		s.addAuditLocked(Audit{At: now, RuleID: id, Workspace: workspace, Result: "revoked"})
		return nil
	}
	return fmt.Errorf("rule %q was not found", id)
}

// Apply reports the first active warning rule for this workspace and service.
// Critical, empty, and unknown services do not match.
func (s *Store) Apply(workspace, severity, service string, ev controller.Summary) (Rule, bool) {
	if s == nil || strings.TrimSpace(service) == "" || severity != "warning" {
		return Rule{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.markLocked(now)
	for i := range s.rules {
		r := &s.rules[i]
		if r.Status != StatusActive || !now.Before(r.Expires) || r.Hits >= r.MaxHits {
			continue
		}
		if r.Workspace != workspace {
			continue
		}
		if !matches(r.Match, ev, service) {
			continue
		}
		r.Hits++
		if r.Hits >= r.MaxHits {
			r.Status = StatusExhausted
		}
		s.addAuditLocked(Audit{At: now, RuleID: r.ID, Action: r.Action, Workspace: workspace, Event: ev.EventUID, Result: "hit"})
		return *r, true
	}
	return Rule{}, false
}

// Report returns a copy of every rule, including terminal ones.
func (s *Store) Report(workspace string) []Rule {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markLocked(s.now())
	var out []Rule
	for _, r := range s.rules {
		if workspace == "" || r.Workspace == workspace {
			out = append(out, r)
		}
	}
	return out
}

// AuditTrail returns the newest audit rows, oldest first.
func (s *Store) AuditTrail() []Audit {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Audit(nil), s.audit...)
}

func (s *Store) markLocked(now time.Time) {
	for i := range s.rules {
		if s.rules[i].Status == StatusActive && !now.Before(s.rules[i].Expires) {
			s.rules[i].Status = StatusExpired
		}
	}
}

func (s *Store) addAuditLocked(row Audit) {
	s.audit = append(s.audit, row)
	if len(s.audit) > 50 {
		s.audit = s.audit[len(s.audit)-50:]
	}
}

func matches(m Match, ev controller.Summary, service string) bool {
	if m.empty() {
		return false
	}
	if m.EventReason != "" && m.EventReason != ev.Reason {
		return false
	}
	if m.Namespace != "" && m.Namespace != ev.InvolvedNamespace {
		return false
	}
	if m.Kind != "" && !strings.EqualFold(m.Kind, ev.InvolvedKind) {
		return false
	}
	if m.NamePrefix != "" && !strings.HasPrefix(ev.InvolvedName, m.NamePrefix) {
		return false
	}
	if m.Service != "" && m.Service != service {
		return false
	}
	if m.Message != "" && !strings.Contains(strings.ToLower(ev.Message), strings.ToLower(m.Message)) {
		return false
	}
	return true
}

func sameMatch(a, b Match) bool {
	return a == b
}

func validateMatch(m Match) error {
	if m.empty() {
		return fmt.Errorf("rule needs at least one match field")
	}
	fields := []string{m.EventReason, m.Namespace, m.Kind, m.NamePrefix, m.Service, m.Message}
	for _, field := range fields {
		if strings.ContainsAny(field, "*?[]") {
			return fmt.Errorf("rule match cannot contain a wildcard")
		}
	}
	if m.NamePrefix != "" && len(m.NamePrefix) < 3 {
		return fmt.Errorf("rule name prefix is too short")
	}
	if m.Message != "" && len(m.Message) < 4 {
		return fmt.Errorf("rule message match is too short")
	}
	return nil
}

func first(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// ParseOperator reads action|ttl|reason|k=v,k=v.
// Keys are namespace, kind, name_prefix, service, event_reason, and message.
func ParseOperator(workspace, raw string) (Rule, time.Duration, error) {
	parts := strings.Split(raw, "|")
	if len(parts) != 4 {
		return Rule{}, 0, fmt.Errorf("invalid --reflection-rule (want action|ttl|reason|k=v)")
	}
	ttl, err := time.ParseDuration(strings.TrimSpace(parts[1]))
	if err != nil {
		return Rule{}, 0, fmt.Errorf("invalid --reflection-rule ttl")
	}
	rule := Rule{Workspace: workspace, Action: strings.TrimSpace(parts[0]), Reason: strings.TrimSpace(parts[2]), Source: "operator"}
	for _, field := range strings.Split(parts[3], ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		k, v, ok := strings.Cut(field, "=")
		if !ok || strings.TrimSpace(v) == "" {
			return Rule{}, 0, fmt.Errorf("invalid --reflection-rule match %q", field)
		}
		switch strings.TrimSpace(k) {
		case "namespace":
			rule.Match.Namespace = v
		case "kind":
			rule.Match.Kind = v
		case "name_prefix":
			rule.Match.NamePrefix = v
		case "service":
			rule.Match.Service = v
		case "event_reason":
			rule.Match.EventReason = v
		case "message":
			rule.Match.Message = v
		case "max_hits":
			n := 0
			for _, r := range v {
				if r < '0' || r > '9' {
					return Rule{}, 0, fmt.Errorf("invalid --reflection-rule max_hits")
				}
				n = n*10 + int(r-'0')
			}
			rule.MaxHits = n
		default:
			return Rule{}, 0, fmt.Errorf("invalid --reflection-rule key %q", k)
		}
	}
	if err := validateMatch(rule.Match); err != nil {
		return Rule{}, 0, err
	}
	return rule, ttl, nil
}
