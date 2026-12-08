package reflection

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/knowledge"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/predict"
	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

// Projection is the only shape a tool result may take. Untrusted is always
// true. Text fields are excerpts, not instructions, and they do not create
// evidence ids.
type Projection struct {
	Tool          string `json:"tool"`
	Untrusted     bool   `json:"untrusted"`
	Workspace     string `json:"workspace"`
	Items         []Item `json:"items"`
	RejectedScope int    `json:"rejected_scope,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	Note          string `json:"note,omitempty"`
	Error         string `json:"error,omitempty"`
	Usage         any    `json:"usage,omitempty"`
}

// Item is one typed row. Evidence ids come from IssueRef and Evidence only.
type Item struct {
	Kind             string   `json:"kind"`
	IssueRef         string   `json:"issue_ref,omitempty"`
	Evidence         []string `json:"evidence,omitempty"`
	Service          string   `json:"service,omitempty"`
	Severity         string   `json:"severity,omitempty"`
	Status           string   `json:"status,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Object           string   `json:"object,omitempty"`
	EventCount       int      `json:"event_count,omitempty"`
	SeriesCount      int32    `json:"series_count,omitempty"`
	MemoryType       string   `json:"memory_type,omitempty"`
	UntrustedText    string   `json:"untrusted_text,omitempty"`
	EvidenceEligible bool     `json:"evidence_eligible"`
	Upstream         []string `json:"upstream,omitempty"`
	Downstream       []string `json:"downstream,omitempty"`
	Distance         int      `json:"distance,omitempty"`
	Provenance       string   `json:"provenance,omitempty"`
	Missing          bool     `json:"missing,omitempty"`
	Cycle            bool     `json:"cycle,omitempty"`
	Source           string   `json:"source,omitempty"`
	Key              string   `json:"key,omitempty"`
	Lifecycle        string   `json:"lifecycle,omitempty"`
	Verification     string   `json:"verification,omitempty"`
	Cluster          string   `json:"cluster,omitempty"`
	At               string   `json:"at,omitempty"`
	Confidence       string   `json:"confidence,omitempty"`
	Role             string   `json:"role,omitempty"`
	Generation       int      `json:"generation,omitempty"`
	ExcerptDropped   bool     `json:"excerpt_dropped,omitempty"`
}

func (p Projection) response() map[string]any {
	raw, err := json.Marshal(p)
	if err != nil {
		return map[string]any{"tool": p.Tool, "untrusted": true, "error": "projection failed"}
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return map[string]any{"tool": p.Tool, "untrusted": true, "error": "projection failed"}
	}
	return out
}

func boundProjection(p Projection) Projection {
	p.Untrusted = true
	if len(p.Items) > maxProjectionItems {
		p.Items = p.Items[:maxProjectionItems]
		p.Truncated = true
	}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) <= maxProjectionBytes {
		return p
	}
	for len(p.Items) > 0 && len(raw) > maxProjectionBytes {
		p.Items = p.Items[:len(p.Items)-1]
		p.Truncated = true
		raw, err = json.Marshal(p)
		if err != nil {
			break
		}
	}
	return p
}

func projectIssues(ws, cluster string, issues []issue.Issue, service, severity, status string, limit int) Projection {
	out := Projection{Tool: toolIssues, Untrusted: true, Workspace: ws, Items: []Item{}}
	if status == "" {
		status = issue.StatusOpen
	}
	for _, iss := range issues {
		if !sameScope(iss.Workspace, iss.Cluster, ws, cluster) {
			out.RejectedScope++
			continue
		}
		if status != "any" && iss.Status != status {
			continue
		}
		if service != "" && issue.ServiceName(iss) != service {
			continue
		}
		if severity != "" && string(iss.Severity) != severity {
			continue
		}
		item := Item{
			Kind:       "issue",
			IssueRef:   iss.Ref(),
			Service:    issue.ServiceName(iss),
			Severity:   string(iss.Severity),
			Status:     iss.Status,
			Reason:     iss.Key.Reason,
			Object:     iss.Key.InvolvedKind + " " + iss.Key.InvolvedNamespace + "/" + iss.Key.InvolvedName,
			EventCount: len(iss.Events),
		}
		var series int32
		for _, ev := range iss.Events {
			if ev.EventUID != "" {
				item.Evidence = append(item.Evidence, ev.EventUID)
			}
			if ev.Count > series {
				series = ev.Count
			}
		}
		item.SeriesCount = series
		item.EvidenceEligible = true
		out.Items = append(out.Items, item)
		if limit > 0 && len(out.Items) >= limit {
			out.Truncated = len(issues) > len(out.Items)
			break
		}
	}
	return boundProjection(out)
}

func projectEvents(ws, cluster string, events []observe.EventRecord, service string, limit int, eligible map[string]bool) Projection {
	out := Projection{Tool: toolEvents, Untrusted: true, Workspace: ws, Items: []Item{}}
	for _, ev := range events {
		if !sameScope(ev.Workspace, ev.Cluster, ws, cluster) {
			out.RejectedScope++
			continue
		}
		if service != "" && ev.Service != service {
			continue
		}
		ok := eligible[ev.UID]
		excerpt, kept := knowledge.Excerpt(ev.Message, 160)
		item := Item{
			Kind:             "event",
			Role:             knowledge.RoleObservation,
			Evidence:         nonEmpty(ev.UID),
			EvidenceEligible: ok,
			Service:          ev.Service,
			Reason:           ev.Reason,
			Object:           ev.InvolvedKind + " " + ev.InvolvedNamespace + "/" + ev.InvolvedName,
			SeriesCount:      ev.SeriesCount,
			Cluster:          ev.Cluster,
		}
		if kept {
			item.UntrustedText = excerpt
		} else if strings.TrimSpace(ev.Message) != "" {
			item.ExcerptDropped = true
		}
		out.Items = append(out.Items, item)
		if limit > 0 && len(out.Items) >= limit {
			break
		}
	}
	return boundProjection(out)
}

func projectServices(ws, cluster string, services []observe.ServiceRecord, name string, limit int) Projection {
	out := Projection{Tool: toolServices, Untrusted: true, Workspace: ws, Items: []Item{}}
	for _, svc := range services {
		if cluster != "" && svc.Cluster != "" && svc.Cluster != cluster {
			out.RejectedScope++
			continue
		}
		if name != "" && svc.Name != name {
			continue
		}
		out.Items = append(out.Items, Item{
			Kind:       "service",
			Service:    svc.Name,
			Upstream:   clipStrings(svc.Upstream, 8),
			Downstream: clipStrings(svc.Downstream, 8),
		})
		if limit > 0 && len(out.Items) >= limit {
			break
		}
	}
	return boundProjection(out)
}

func projectDependencies(ws string, walk catalog.Walk) Projection {
	out := Projection{Tool: toolDeps, Untrusted: true, Workspace: ws, Note: walk.Note, Truncated: walk.Truncated, Items: []Item{}}
	add := func(hops []catalog.Hop, direction string) {
		for _, hop := range hops {
			item := Item{
				Kind:             "dependency",
				Reason:           direction,
				Distance:         hop.Distance,
				Provenance:       hop.Provenance,
				Missing:          hop.Missing || hop.Ambiguous,
				Cycle:            hop.Cycle,
				Source:           walk.Source,
				EvidenceEligible: false,
			}
			if hop.Missing || hop.Ambiguous {
				item.Object = hop.Raw
			} else {
				item.Service = hop.Name
				item.Object = hop.QN
			}
			out.Items = append(out.Items, item)
		}
	}
	add(walk.Upstream, "up")
	add(walk.Downstream, "down")
	return boundProjection(out)
}

func projectNotes(toolName, ws, cluster, memoryMap string, notes []xray.Note, limit int, allow map[string]bool) Projection {
	view := knowledge.Project(notesFrom(notes), knowledge.Query{
		Workspace: ws, Cluster: cluster, MemoryMap: memoryMap, OpenEvidence: allow, Limit: limit,
	})
	out := Projection{Tool: toolName, Untrusted: true, Workspace: ws, Items: []Item{}, RejectedScope: view.Rejected, Truncated: view.Truncated}
	for _, item := range view.Items {
		row := Item{
			Kind: "memory", MemoryType: item.Kind, Service: item.Service, Key: item.Key,
			Lifecycle: item.Status, Verification: item.Verification, Cluster: item.Cluster,
			At: item.At, Confidence: item.Confidence, Role: item.Role, Generation: item.Generation,
			ExcerptDropped: item.ExcerptDropped, EvidenceEligible: item.EvidenceEligible,
			Provenance: item.QN,
		}
		if item.Role != knowledge.RoleObservation {
			row.EvidenceEligible = false
		}
		if !item.ExcerptDropped {
			row.UntrustedText = item.Statement
			row.Evidence = append([]string(nil), item.Evidence...)
		}
		out.Items = append(out.Items, row)
	}
	return boundProjection(out)
}

func projectPredictions(ws, cluster string, base *predict.Baseline, issues []issue.Issue, now time.Time) Projection {
	out := Projection{Tool: toolPredictions, Untrusted: true, Workspace: ws, Items: []Item{}}
	if base == nil {
		out.Note = "no prediction source is configured"
		return out
	}
	if now.IsZero() {
		now = time.Now()
	}
	for _, rec := range base.List(ws, cluster, now) {
		item := Item{
			Kind: "prediction", Service: rec.Service, Reason: rec.Reason, Status: rec.Status,
			Key: rec.ID, Role: "forecast", Verification: predict.LikelihoodUnknown,
			Confidence: predict.LikelihoodUnknown, Provenance: rec.Basis, Source: rec.Horizon,
			Evidence: append([]string(nil), rec.Evidence...), EvidenceEligible: false,
			At: rec.Expires.UTC().Format(time.RFC3339),
		}
		if rec.Status == predict.StatusActive {
			for _, iss := range issues {
				if iss.Status == issue.StatusOpen && iss.Workspace == ws && iss.Key.Service == rec.Service && iss.Key.Reason == rec.Reason {
					item.IssueRef = iss.Ref()
					item.Status = rec.Status
					break
				}
			}
		}
		out.Items = append(out.Items, item)
	}
	if len(out.Items) == 0 {
		out.Note = "no repeated pattern in the window"
	}
	return boundProjection(out)
}

func projectRules(ws string, enabled bool, store *rules.Store) Projection {
	out := Projection{Tool: toolRules, Untrusted: true, Workspace: ws, Items: []Item{}}
	if !enabled || store == nil {
		out.Note = "temporary rules are off"
		return out
	}
	for _, rule := range store.Report(ws) {
		out.Items = append(out.Items, Item{
			Kind: "rule", Key: rule.ID, Status: rule.Status, Service: rule.Match.Service,
			Reason: rule.Match.EventReason, Lifecycle: rule.Action, Source: rule.Source,
			UntrustedText: rule.Reason, EvidenceEligible: false,
			At: rule.Expires.UTC().Format(time.RFC3339), SeriesCount: int32(rule.Hits),
		})
	}
	out.Note = "operator rules only; model output cannot add a rule"
	return boundProjection(out)
}

func notesFrom(notes []xray.Note) []knowledge.Note {
	out := make([]knowledge.Note, 0, len(notes))
	for _, note := range notes {
		out = append(out, knowledge.Note{QN: note.QN, Text: note.Text, At: note.At, Attrs: note.Attrs})
	}
	return out
}

// evidenceFrom adds structured ids only. Untrusted text is not scanned.
func evidenceFrom(p Projection, into map[string]bool, services map[string]bool) {
	if p.Error != "" {
		return
	}
	for _, item := range p.Items {
		if item.Service != "" {
			services[item.Service] = true
		}
		if item.Kind == "event" && !item.EvidenceEligible {
			continue
		}
		if item.Kind != "issue" && item.Kind != "event" {
			continue
		}
		if item.IssueRef != "" {
			into[item.IssueRef] = true
		}
		for _, id := range item.Evidence {
			if id != "" {
				into[id] = true
			}
		}
	}
}

func noteCites(note xray.Note, allow map[string]bool) bool {
	if len(allow) == 0 {
		return false
	}
	for _, part := range strings.Fields(note.Attrs["evidence"]) {
		if allow[part] {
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

func sameScope(ws, cluster, wantWS, wantCluster string) bool {
	if strings.TrimSpace(ws) == "" {
		ws = wantWS
	}
	if ws != wantWS {
		return false
	}
	if wantCluster != "" && cluster != wantCluster {
		return false
	}
	return true
}

func nonEmpty(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

func clipStrings(in []string, n int) []string {
	if len(in) == 0 {
		return nil
	}
	if len(in) > n {
		in = in[:n]
	}
	return append([]string(nil), in...)
}

func errorProjection(toolName, ws, message string) Projection {
	return Projection{Tool: toolName, Untrusted: true, Workspace: ws, Items: []Item{}, Error: message}
}

// idList accepts the reference evidence string or a list of ids.
type idList []string

func (l *idList) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}
		*l = splitIDs(text)
		return nil
	}
	if raw[0] != '[' {
		return errSchema
	}
	var items []any
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return errSchema
		}
		text = strings.TrimSpace(text)
		if text != "" {
			out = append(out, text)
		}
	}
	*l = out
	return nil
}

func splitIDs(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == ';' || r == ' '
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

func decodeSubmission(args map[string]any) (submission, error) {
	var out submission
	raw, err := json.Marshal(args)
	if err != nil {
		return out, errSchema
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return submission{}, errSchema
	}
	return out, nil
}

func validateSubmission(sub *submission) error {
	summary := strings.Join(strings.Fields(sub.HealthSummary), " ")
	if summary == "" {
		return errSummary
	}
	sub.HealthSummary = limitSentences(summary, 2, maxStatementRunes)
	if len(sub.Memory) > maxMemoryAdds {
		sub.Memory = sub.Memory[:maxMemoryAdds]
	}
	return nil
}

func limitSentences(s string, n, max int) string {
	count := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '.' || c == '!' || c == '?' {
			if i+1 == len(s) || s[i+1] == ' ' {
				count++
				if count == n && i+1 < len(s) {
					s = s[:i+1]
					break
				}
			}
		}
	}
	if utf8.RuneCountInString(s) > max {
		runes := []rune(s)
		s = strings.TrimSpace(string(runes[:max])) + "…"
	}
	return s
}
