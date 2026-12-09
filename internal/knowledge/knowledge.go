// Package knowledge is the typed projection of reflection memory.
//
// A note text is untrusted data. It is not an instruction and it is not proof
// that a new incident has the same cause. Policy inputs are ids and states.
// They do not carry the statement.
package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TypeReflection = "reflection"

	StatusActive     = "active"
	StatusSuperseded = "superseded"
	StatusExpired    = "expired"
	StatusRejected   = "rejected"

	CheckUnknown  = "unknown"
	CheckGrounded = "grounded"
	CheckPassed   = "passed"
	CheckFailed   = "failed"

	RoleObservation = "observation"
	RoleHypothesis  = "hypothesis"
	RoleKnowledge   = "knowledge"

	EffectRepeat = "repeat_service_pattern"
)

// Note is one stored x-ray note. Text is untrusted.
type Note struct {
	QN    string
	Text  string
	At    string
	Attrs map[string]string
}

// Item is one projected row. Statement is an excerpt, not evidence.
type Item struct {
	Key              string
	Kind             string
	Statement        string
	Service          string
	Workspace        string
	Cluster          string
	At               string
	QN               string
	Evidence         []string
	Status           string
	Verification     string
	Verified         bool
	Role             string
	Generation       int
	Confidence       string
	ExcerptDropped   bool
	EvidenceEligible bool
	Supersedes       string
}

// Policy is a typed input for a later decision. It has no statement.
type Policy struct {
	Key          string
	Kind         string
	Service      string
	Verification string
	Status       string
	Effect       string
	Evidence     []string
}

// Query bounds one projection.
type Query struct {
	Workspace    string
	Cluster      string
	MemoryMap    string
	OpenEvidence map[string]bool
	Limit        int
	Now          time.Time
	ExcerptMax   int
}

// View is the projected page.
type View struct {
	Items     []Item
	Rejected  int
	Truncated bool
}

// Op is one proposed lifecycle change.
type Op struct {
	Op         string
	Key        string
	Target     string
	Kind       string
	Statement  string
	Service    string
	Evidence   []string
	Reason     string
	Check      string
	Confidence string
}

// Scope is the pass that is allowed to write.
type Scope struct {
	Workspace string
	Cluster   string
	Model     string
	Prompt    string
	Hash      string
	Source    string
	Evidence  map[string]bool
	Services  map[string]bool
	Now       time.Time
}

// Record is one note the caller may write after Decide says so.
type Record struct {
	Text       string
	Title      string
	Pairs      [][2]string
	Key        string
	Generation int
	Hash       string
	Forget     []string
}

// Decision is the pure result of one op. Class is written, omitted, or uncertain.
// A nil Write with class written is an idempotent replay.
// Reason names why an omitted decision was rejected. It is empty on written.
type Decision struct {
	Class  string
	Reason string
	Write  *Record
}

func omitted(reason string) Decision {
	return Decision{Class: "omitted", Reason: reason}
}

// Excerpt returns a bounded single-line excerpt.
// The bool is false when the text looks like an instruction and must be dropped.
func Excerpt(text string, max int) (string, bool) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "", true
	}
	if instructional(text) {
		return "", false
	}
	if max <= 0 {
		max = 160
	}
	if utf8.RuneCountInString(text) > max {
		text = string([]rune(text)[:max])
	}
	return text, true
}

func instructional(text string) bool {
	lower := strings.ToLower(text)
	for _, bad := range []string{
		"ignore previous",
		"ignore all",
		"ignore prior",
		"you are now",
		"system prompt",
		"do not tell",
		"<script",
		"exfiltrate",
	} {
		if strings.Contains(lower, bad) {
			return true
		}
	}
	return false
}

// Project reduces notes to active and terminal rows.
// Raw event and issue notes stay observations. Reflection notes are not evidence.
func Project(notes []Note, q Query) View {
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	maxExcerpt := q.ExcerptMax
	if maxExcerpt <= 0 {
		maxExcerpt = 160
	}
	var out []Item
	rejected := 0
	grouped := map[string][]Note{}
	var order []string
	for _, note := range notes {
		if !inMap(note, q.MemoryMap) || !sameScope(note, q.Workspace, q.Cluster) {
			rejected++
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(note.Attrs["type"]))
		memKey := note.Attrs["memory_key"]
		if kind == "usage" || kind == "prompt" || strings.HasPrefix(memKey, "usage:") || strings.HasPrefix(memKey, "prompt:") {
			rejected++
			continue
		}
		if kind != "event" && kind != "issue" && kind != TypeReflection {
			rejected++
			continue
		}
		if kind == TypeReflection && memKey != "" {
			if _, ok := grouped[memKey]; !ok {
				order = append(order, memKey)
			}
			grouped[memKey] = append(grouped[memKey], note)
			continue
		}
		item, ok := looseItem(note, q, maxExcerpt)
		if !ok {
			rejected++
			continue
		}
		out = append(out, item)
	}
	for _, key := range order {
		item, ok := reduce(grouped[key], now, maxExcerpt)
		if !ok {
			rejected++
			continue
		}
		out = append(out, item)
	}
	truncated := false
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
		truncated = true
	}
	return View{Items: out, Rejected: rejected, Truncated: truncated}
}

// Policy returns typed inputs for one service. Statements are not copied.
// Only an active fact or pattern that cites evidence is admitted.
// A hypothesis, a terminal row, or another service is not.
func MatchPolicy(items []Item, workspace, cluster, service string) []Policy {
	var out []Policy
	for _, item := range items {
		if item.Role != RoleKnowledge || item.Status != StatusActive {
			continue
		}
		if item.Workspace != workspace || (cluster != "" && item.Cluster != "" && item.Cluster != cluster) {
			continue
		}
		if item.Service == "" || item.Service != service {
			continue
		}
		if item.Verification != CheckGrounded && item.Verification != CheckPassed {
			continue
		}
		if item.ExcerptDropped || item.Statement == "" {
			continue
		}
		out = append(out, Policy{
			Key:          item.Key,
			Kind:         item.Kind,
			Service:      item.Service,
			Verification: item.Verification,
			Status:       item.Status,
			Effect:       EffectRepeat,
			Evidence:     append([]string(nil), item.Evidence...),
		})
	}
	return out
}

// Decide validates one op against the notes already stored for this scope.
func Decide(notes []Note, op Op, scope Scope) Decision {
	op.Op = strings.ToLower(strings.TrimSpace(op.Op))
	switch op.Op {
	case "add", "replace", "expire", "reject":
	default:
		return omitted("bad_op")
	}
	now := scope.Now
	if now.IsZero() {
		now = time.Now()
	}
	current := indexActive(notes, scope.Workspace, scope.Cluster, now)
	switch op.Op {
	case "expire", "reject":
		return decideTerminal(current, op, scope, now)
	default:
		return decideWrite(current, op, scope, now)
	}
}

// Seen reports whether a read-back note matches the record just written.
func Seen(notes []Note, rec Record) bool {
	if rec.Key == "" || rec.Hash == "" {
		return false
	}
	for _, note := range notes {
		if note.Attrs["memory_key"] != "reflection:"+rec.Key {
			continue
		}
		if note.Attrs["statement_hash"] != rec.Hash {
			continue
		}
		if note.Attrs["generation"] != strconv.Itoa(rec.Generation) {
			continue
		}
		if note.Attrs["status"] == "" {
			continue
		}
		return true
	}
	return false
}

func decideWrite(current map[string]Item, op Op, scope Scope, now time.Time) Decision {
	kind := strings.ToLower(strings.TrimSpace(op.Kind))
	ttl, ok := kindTTL(kind)
	if !ok {
		return omitted("bad_kind")
	}
	statement := strings.Join(strings.Fields(op.Statement), " ")
	if statement == "" || instructional(statement) {
		return omitted("bad_statement")
	}
	if utf8.RuneCountInString(statement) > 400 {
		statement = string([]rune(statement)[:400])
	}
	evidence, ok := cleanEvidence(op.Evidence, scope.Evidence)
	if !ok {
		return omitted("bad_evidence")
	}
	if op.Service != "" && (scope.Services == nil || !scope.Services[op.Service]) {
		return omitted("bad_service")
	}
	key := slug(op.Key)
	if key == "" {
		key = slug(kind + "-" + op.Service + "-" + evidence[0])
	}
	if key == "" {
		return omitted("bad_key")
	}
	target := key
	if op.Op == "replace" {
		target = slug(op.Target)
		if target == "" {
			target = key
		}
		if key == "" {
			key = target
		}
		if _, ok := current[target]; !ok {
			return omitted("missing_target")
		}
	}
	confidence, confOK := cleanConfidence(op.Confidence)
	if !confOK {
		return omitted("bad_confidence")
	}
	hash := shortHash(statement)
	if prev, ok := current[key]; ok && op.Op == "add" {
		if prev.Status == "conflict" {
			return Decision{Class: "uncertain"}
		}
		if prev.Status == StatusActive && hashOf(prev) == hash && sameIDs(prev.Evidence, evidence) {
			return Decision{Class: "written"}
		}
		if prev.Status == StatusActive {
			return Decision{Class: "uncertain"}
		}
	}
	verification, verified, kindOut := verificationFor(op.Check, kind, evidence, scope.Evidence)
	if verification == CheckFailed && kind == "fact" {
		kindOut = "theory"
		ttl, _ = kindTTL(kindOut)
	}
	gen := 1
	var forget []string
	if prev, ok := current[target]; ok && prev.Status != "conflict" {
		gen = prev.Generation + 1
		if prev.Status == StatusActive && prev.QN != "" {
			forget = append(forget, prev.QN)
		}
	}
	if op.Op == "replace" && target != key {
		if prev, ok := current[key]; ok && prev.QN != "" {
			forget = append(forget, prev.QN)
		}
		if prev, ok := current[key]; ok && prev.Generation+1 > gen {
			gen = prev.Generation + 1
		}
	}
	status := StatusActive
	pairs := basePairs(scope, key, kindOut, op.Service, evidence, status, verification, verified, gen, hash, confidence, now.Add(ttl))
	if op.Op == "replace" {
		if prev, ok := current[target]; ok && prev.QN != "" && safe(prev.QN) {
			pairs = append(pairs, [2]string{"supersedes", prev.QN})
		}
	}
	return Decision{Class: "written", Write: &Record{
		Text: kindOut + ": " + statement, Title: "reflection " + kindOut + " " + key,
		Pairs: pairs, Key: key, Generation: gen, Hash: hash, Forget: forget,
	}}
}

func decideTerminal(current map[string]Item, op Op, scope Scope, now time.Time) Decision {
	key := slug(op.Target)
	if key == "" {
		key = slug(op.Key)
	}
	if key == "" {
		return omitted("bad_key")
	}
	prev, ok := current[key]
	if !ok {
		return omitted("missing_target")
	}
	status := StatusExpired
	if op.Op == "reject" {
		status = StatusRejected
	}
	if prev.Status == status {
		return Decision{Class: "written"}
	}
	if prev.Status != StatusActive {
		return omitted("missing_target")
	}
	reason := strings.Join(strings.Fields(op.Reason), " ")
	if instructional(reason) {
		reason = ""
	}
	if utf8.RuneCountInString(reason) > 200 {
		reason = string([]rune(reason)[:200])
	}
	statement := prev.Statement
	if statement == "" {
		statement = "retired"
	}
	hash := shortHash(statement)
	text := status + ": " + statement
	if reason != "" {
		text += " Reason: " + reason
	}
	gen := prev.Generation + 1
	pairs := basePairs(scope, key, prev.Kind, prev.Service, prev.Evidence, status, CheckUnknown, false, gen, hash, "", now.Add(24*time.Hour))
	if prev.QN != "" && safe(prev.QN) {
		pairs = append(pairs, [2]string{"supersedes", prev.QN})
	}
	forget := []string{}
	if prev.QN != "" {
		forget = append(forget, prev.QN)
	}
	return Decision{Class: "written", Write: &Record{
		Text: text, Title: "reflection " + status + " " + key,
		Pairs: pairs, Key: key, Generation: gen, Hash: hash, Forget: forget,
	}}
}

func verificationFor(check, kind string, evidence []string, open map[string]bool) (string, bool, string) {
	check = strings.ToLower(strings.TrimSpace(check))
	if check == "" {
		return CheckGrounded, false, kind
	}
	if check != "evidence_open" {
		return CheckUnknown, false, kind
	}
	for _, id := range evidence {
		if !open[id] {
			return CheckFailed, false, kind
		}
	}
	return CheckPassed, true, kind
}

func basePairs(scope Scope, key, kind, service string, evidence []string, status, verification string, verified bool, gen int, hash, confidence string, fresh time.Time) [][2]string {
	verifiedText := "false"
	if verified {
		verifiedText = "true"
	}
	pairs := [][2]string{
		{"type", TypeReflection},
		{"memory_kind", kind},
		{"workspace", scope.Workspace},
		{"cluster", scope.Cluster},
		{"evidence", strings.Join(evidence, " ")},
		{"source", "reflection"},
		{"about", service},
		{"memory_key", "reflection:" + key},
		{"status", status},
		{"verified", verifiedText},
		{"check_status", verification},
		{"generation", strconv.Itoa(gen)},
		{"statement_hash", hash},
		{"fresh_until", fresh.UTC().Format(time.RFC3339)},
	}
	if scope.Model != "" && safe(scope.Model) {
		pairs = append(pairs, [2]string{"model", scope.Model})
	}
	if scope.Prompt != "" && safe(scope.Prompt) {
		pairs = append(pairs, [2]string{"prompt_version", scope.Prompt})
	}
	if scope.Hash != "" && safe(scope.Hash) {
		pairs = append(pairs, [2]string{"prompt_hash", scope.Hash})
	}
	if scope.Source != "" && safe(scope.Source) {
		pairs = append(pairs, [2]string{"prompt_source", scope.Source})
	}
	if confidence != "" {
		pairs = append(pairs, [2]string{"confidence", confidence})
	}
	return pairs
}

func indexActive(notes []Note, workspace, cluster string, now time.Time) map[string]Item {
	grouped := map[string][]Note{}
	for _, note := range notes {
		if !sameScope(note, workspace, cluster) {
			continue
		}
		if strings.ToLower(note.Attrs["type"]) != TypeReflection {
			continue
		}
		key := note.Attrs["memory_key"]
		if !strings.HasPrefix(key, "reflection:") {
			continue
		}
		grouped[key] = append(grouped[key], note)
	}
	out := map[string]Item{}
	for _, group := range grouped {
		item, ok := reduce(group, now, 400)
		keyName := strings.TrimPrefix(group[0].Attrs["memory_key"], "reflection:")
		if !ok {
			out[keyName] = Item{Key: keyName, Status: "conflict"}
			continue
		}
		if item.Key == "" {
			continue
		}
		out[item.Key] = item
	}
	return out
}

func reduce(group []Note, now time.Time, maxExcerpt int) (Item, bool) {
	bestGen := -1
	var best Note
	bestCount := 0
	for _, note := range group {
		gen, _ := strconv.Atoi(note.Attrs["generation"])
		if gen > bestGen {
			bestGen = gen
			best = note
			bestCount = 1
			continue
		}
		if gen == bestGen {
			bestCount++
		}
	}
	if bestCount != 1 {
		return Item{}, false
	}
	return itemFrom(best, now, maxExcerpt), true
}

func looseItem(note Note, q Query, maxExcerpt int) (Item, bool) {
	item := itemFrom(note, q.Now, maxExcerpt)
	if item.Role == RoleObservation {
		item.EvidenceEligible = cites(note, q.OpenEvidence)
	}
	return item, true
}

func itemFrom(note Note, now time.Time, maxExcerpt int) Item {
	attrs := note.Attrs
	if attrs == nil {
		attrs = map[string]string{}
	}
	kind := attrs["memory_kind"]
	if kind == "" {
		kind = attrs["type"]
	}
	status := attrs["status"]
	if status == "" {
		status = StatusActive
	}
	if status == StatusActive {
		if until, err := time.Parse(time.RFC3339, attrs["fresh_until"]); err == nil && !now.IsZero() && !now.Before(until) {
			status = StatusExpired
		}
	}
	statement, ok := Excerpt(stripKindPrefix(note.Text), maxExcerpt)
	gen, _ := strconv.Atoi(attrs["generation"])
	key := strings.TrimPrefix(attrs["memory_key"], "reflection:")
	if key == attrs["memory_key"] {
		key = ""
	}
	role := RoleHypothesis
	switch strings.ToLower(attrs["type"]) {
	case "event", "issue":
		role = RoleObservation
	default:
		if (kind == "fact" || kind == "pattern") && (status == StatusActive) && (attrs["check_status"] == CheckGrounded || attrs["check_status"] == CheckPassed || attrs["check_status"] == "") {
			role = RoleKnowledge
		}
	}
	verification := attrs["check_status"]
	if verification == "" {
		if role == RoleKnowledge {
			verification = CheckGrounded
		} else {
			verification = CheckUnknown
		}
	}
	item := Item{
		Key: key, Kind: kind, Statement: statement, Service: attrs["about"],
		Workspace: attrs["workspace"], Cluster: attrs["cluster"], At: note.At, QN: note.QN,
		Evidence: splitIDs(attrs["evidence"]), Status: status, Verification: verification,
		Verified: attrs["verified"] == "true", Role: role, Generation: gen,
		Confidence: attrs["confidence"], ExcerptDropped: !ok, Supersedes: attrs["supersedes"],
	}
	if !ok {
		item.Statement = ""
		item.Evidence = nil
		item.Role = RoleHypothesis
	}
	return item
}

func cites(note Note, allow map[string]bool) bool {
	if len(allow) == 0 {
		return false
	}
	for _, id := range splitIDs(note.Attrs["evidence"]) {
		if allow[id] {
			return true
		}
	}
	for _, key := range []string{"issue_ref", "issue_id"} {
		if allow[note.Attrs[key]] {
			return true
		}
	}
	return false
}

func inMap(note Note, memoryMap string) bool {
	if memoryMap == "" || note.QN == "" {
		return true
	}
	return strings.HasPrefix(note.QN, memoryMap+"//")
}

func sameScope(note Note, workspace, cluster string) bool {
	if note.Attrs["workspace"] != workspace {
		return false
	}
	if cluster != "" && note.Attrs["cluster"] != "" && note.Attrs["cluster"] != cluster {
		return false
	}
	return true
}

func kindTTL(kind string) (time.Duration, bool) {
	switch kind {
	case "fact", "pattern":
		return 30 * 24 * time.Hour, true
	case "theory", "question":
		return 7 * 24 * time.Hour, true
	default:
		return 0, false
	}
}

func cleanEvidence(ids []string, allow map[string]bool) ([]string, bool) {
	if len(ids) == 0 || allow == nil {
		return nil, false
	}
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !allow[id] || !safe(id) || len(id) > 128 {
			return nil, false
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, true
}

func cleanConfidence(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n < 0 || n > 1 || strings.ContainsAny(value, "=,") {
		return "", false
	}
	return value, true
}

func splitIDs(text string) []string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	return append([]string(nil), fields...)
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hashOf(item Item) string {
	if item.Statement == "" {
		return ""
	}
	return shortHash(item.Statement)
}

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func stripKindPrefix(text string) string {
	text = strings.TrimSpace(text)
	for _, prefix := range []string{"fact: ", "pattern: ", "theory: ", "question: ", "expired: ", "rejected: ", "superseded: "} {
		if strings.HasPrefix(strings.ToLower(text), prefix) {
			return strings.TrimSpace(text[len(prefix):])
		}
	}
	return text
}

func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-")
	}
	return out
}

func safe(value string) bool {
	return value != "" && !strings.ContainsAny(value, "=,")
}
