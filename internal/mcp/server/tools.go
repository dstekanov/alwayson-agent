package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

const (
	pageDefault = 50
	pageMax     = 100
)

var (
	issueSortFields = map[string]bool{"severity": true, "last_seen": true, "opened": true, "issue_id": true, "service": true}
	eventSortFields = map[string]bool{"last_seen": true, "first_seen": true, "series_count": true, "reason": true, "service": true, "uid": true}
	serviceSorts    = map[string]bool{"name": true, "last_resolved": true, "blast_radius": true, "tier": true, "open_issue_count": true}
	issueFields     = map[string]bool{"issue_id": true, "process": true, "issue_ref": true, "workspace": true, "cluster": true, "service": true, "severity": true, "starting_severity": true, "status": true, "series_count": true, "event_count": true, "first_seen": true, "last_seen": true, "memory": true, "tier": true, "team": true, "blast_radius": true, "events": true, "decision": true}
	eventFields     = map[string]bool{"uid": true, "resource_version": true, "namespace": true, "event_name": true, "reason": true, "message": true, "involved_kind": true, "involved_namespace": true, "involved_name": true, "series_count": true, "suppressed_callbacks": true, "service": true, "outcome": true, "memory": true, "workspace": true, "cluster": true, "first_seen": true, "last_seen": true}
	serviceFields   = map[string]bool{"name": true, "qn": true, "namespace": true, "domain": true, "tier": true, "team": true, "blast_radius": true, "downstream": true, "upstream": true, "downstream_count": true, "upstream_count": true, "dependents": true, "missing_edges": true, "open_issue_count": true, "cluster": true, "source": true, "last_resolved": true}
)

type sortKey struct {
	field string
	desc  bool
}

func (s *Server) getIssues(_ context.Context, _ *mcp.CallToolRequest, in issueArgs) (*mcp.CallToolResult, issueOut, error) {
	empty := issueOut{Issues: []map[string]any{}}
	if s == nil || s.src.Issues == nil {
		empty.Note = "issue store is not configured"
		return nil, empty, nil
	}
	q, err := parseIssueQuery(in)
	if err != nil {
		return nil, empty, err
	}
	if id := strings.TrimSpace(in.IssueID); id != "" {
		iss, ok := s.src.Issues.Get(id)
		if !ok {
			empty.Note = "no issue with issue_id=" + id
			return nil, empty, nil
		}
		items, err := projectAll([]issueItem{newIssueItem(iss)}, q.fields, issueFields)
		if err != nil {
			return nil, empty, err
		}
		return nil, issueOut{Issues: items, Total: 1}, nil
	}
	var views []issueItem
	for _, iss := range s.src.Issues.List() {
		if matchIssue(iss, q) {
			views = append(views, newIssueItem(iss))
		}
	}
	sort.SliceStable(views, func(i, j int) bool { return lessIssue(views[i], views[j], q.sort) })
	page, total, next, err := cutPage(views, q.limit, q.offset)
	if err != nil {
		return nil, empty, err
	}
	items, err := projectAll(page, q.fields, issueFields)
	if err != nil {
		return nil, empty, err
	}
	return nil, issueOut{Issues: items, Total: total, NextOffset: next}, nil
}

func (s *Server) getEvents(_ context.Context, _ *mcp.CallToolRequest, in eventArgs) (*mcp.CallToolResult, eventOut, error) {
	empty := eventOut{Events: []map[string]any{}}
	if s == nil || s.src.Events == nil {
		empty.Note = "event buffer is not configured"
		return nil, empty, nil
	}
	q, err := parseEventQuery(in)
	if err != nil {
		return nil, empty, err
	}
	var views []eventItem
	for _, rec := range s.src.Events.List() {
		if matchEvent(rec, q, in) {
			views = append(views, newEventItem(rec))
		}
	}
	if strings.TrimSpace(in.UID) != "" || strings.TrimSpace(in.EventName) != "" {
		items, err := projectAll(views, q.fields, eventFields)
		if err != nil {
			return nil, empty, err
		}
		out := eventOut{Events: items, Total: len(views)}
		if len(views) == 0 {
			out.Note = "no matching event"
			out.Events = []map[string]any{}
		}
		return nil, out, nil
	}
	sort.SliceStable(views, func(i, j int) bool { return lessEvent(views[i], views[j], q.sort) })
	page, total, next, err := cutPage(views, q.limit, q.offset)
	if err != nil {
		return nil, empty, err
	}
	items, err := projectAll(page, q.fields, eventFields)
	if err != nil {
		return nil, empty, err
	}
	return nil, eventOut{Events: items, Total: total, NextOffset: next}, nil
}

func (s *Server) getServices(_ context.Context, _ *mcp.CallToolRequest, in serviceArgs) (*mcp.CallToolResult, serviceOut, error) {
	empty := serviceOut{Services: []map[string]any{}}
	g, ok := s.readGraph()
	if !ok {
		empty.Note = "service catalog is not configured"
		return nil, empty, nil
	}
	q, err := parseServiceQuery(in)
	if err != nil {
		return nil, empty, err
	}
	if name, qn := strings.TrimSpace(in.Name), strings.TrimSpace(in.QN); name != "" || qn != "" {
		return s.oneService(g, name, qn, q)
	}
	var views []serviceItem
	for _, node := range g.Nodes() {
		item, rec := s.serviceView(g, node)
		if matchService(item, rec, q, in) {
			views = append(views, item)
		}
	}
	sort.SliceStable(views, func(i, j int) bool { return lessService(views[i], views[j], q.sort) })
	page, total, next, err := cutPage(views, q.limit, q.offset)
	if err != nil {
		return nil, empty, err
	}
	items, err := projectAll(page, q.fields, serviceFields)
	if err != nil {
		return nil, empty, err
	}
	out := serviceOut{Services: items, Total: total, NextOffset: next, Source: g.Source(), Stale: g.Stale()}
	if total == 0 && g.Note() != "" {
		out.Note = g.Note()
	}
	return nil, out, nil
}

type query struct {
	status      string
	service     []string
	severity    []string
	minSeverity issue.Severity
	hasMin      bool
	tiers       []int
	minTier     *int
	maxTier     *int
	minBlast    *float64
	maxBlast    *float64
	workspace   string
	cluster     string
	since       *time.Time
	until       *time.Time
	timeField   string
	sort        []sortKey
	fields      []string
	limit       int
	offset      int
	team        []string
	reason      []string
	namespace   []string
	outcome     []string
	open        *bool
}

func parseIssueQuery(in issueArgs) (query, error) {
	var q query
	var err error
	if q.status, err = parseStatus(in.Status); err != nil {
		return q, err
	}
	if q.severity, q.minSeverity, q.hasMin, err = parseSeverities(in.Severity, in.MinSeverity); err != nil {
		return q, err
	}
	if q.tiers, q.minTier, q.maxTier, err = parseTiers(in.Tier, in.MinTier, in.MaxTier); err != nil {
		return q, err
	}
	if q.minBlast, q.maxBlast, err = parseBlastBounds(in.MinBlast, in.MaxBlast); err != nil {
		return q, err
	}
	if q.since, q.until, q.timeField, err = parseWindow(in.Since, in.Until, in.TimeField, []string{"opened", "last_seen"}, "last_seen"); err != nil {
		return q, err
	}
	if q.sort, err = parseSort(in.Sort, issueSortFields, []sortKey{{"severity", true}, {"last_seen", true}, {"issue_id", false}}); err != nil {
		return q, err
	}
	if q.fields, err = parseFields(in.Fields, issueFields); err != nil {
		return q, err
	}
	q.service, q.workspace, q.cluster = in.Service, strings.TrimSpace(in.Workspace), strings.TrimSpace(in.Cluster)
	q.limit, q.offset = in.Limit, in.Offset
	return q, nil
}

func parseEventQuery(in eventArgs) (query, error) {
	var q query
	var err error
	if q.since, q.until, q.timeField, err = parseWindow(in.Since, in.Until, in.TimeField, []string{"first_seen", "last_seen"}, "last_seen"); err != nil {
		return q, err
	}
	if q.sort, err = parseSort(in.Sort, eventSortFields, []sortKey{{"last_seen", true}, {"uid", false}}); err != nil {
		return q, err
	}
	if q.fields, err = parseFields(in.Fields, eventFields); err != nil {
		return q, err
	}
	q.service, q.reason, q.namespace, q.outcome = in.Service, in.Reason, in.Namespace, in.Outcome
	q.workspace, q.cluster = strings.TrimSpace(in.Workspace), strings.TrimSpace(in.Cluster)
	q.limit, q.offset = in.Limit, in.Offset
	return q, nil
}

func parseServiceQuery(in serviceArgs) (query, error) {
	var q query
	var err error
	if q.tiers, q.minTier, q.maxTier, err = parseTiers(in.Tier, in.MinTier, in.MaxTier); err != nil {
		return q, err
	}
	if q.minBlast, q.maxBlast, err = parseBlastBounds(in.MinBlast, in.MaxBlast); err != nil {
		return q, err
	}
	if q.since, q.until, q.timeField, err = parseWindow(in.Since, in.Until, in.TimeField, []string{"last_resolved"}, "last_resolved"); err != nil {
		return q, err
	}
	if q.sort, err = parseSort(in.Sort, serviceSorts, []sortKey{{"name", false}}); err != nil {
		return q, err
	}
	if q.fields, err = parseFields(in.Fields, serviceFields); err != nil {
		return q, err
	}
	q.service, q.team, q.cluster, q.open = in.Service, in.Team, strings.TrimSpace(in.Cluster), in.HasOpenIssues
	q.limit, q.offset = in.Limit, in.Offset
	return q, nil
}

func parseStatus(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "open":
		return "open", nil
	case "any":
		return "any", nil
	case "closed":
		return "closed", nil
	default:
		return "", fmt.Errorf("invalid status %q", raw)
	}
}

func parseSeverities(list []string, min string) ([]string, issue.Severity, bool, error) {
	var out []string
	for _, item := range list {
		sev, ok := exactSeverity(item)
		if !ok {
			return nil, "", false, fmt.Errorf("invalid severity %q", item)
		}
		out = append(out, string(sev))
	}
	min = strings.TrimSpace(min)
	if min == "" {
		return out, "", false, nil
	}
	sev, ok := exactSeverity(min)
	if !ok {
		return nil, "", false, fmt.Errorf("invalid min_severity %q", min)
	}
	return out, sev, true, nil
}

func exactSeverity(raw string) (issue.Severity, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "info":
		return issue.Info, true
	case "warning":
		return issue.Warning, true
	case "critical":
		return issue.Critical, true
	default:
		return "", false
	}
}

func parseTiers(list []int, min, max *int) ([]int, *int, *int, error) {
	if min != nil && max != nil && *min > *max {
		return nil, nil, nil, fmt.Errorf("min_tier %d is above max_tier %d", *min, *max)
	}
	return append([]int(nil), list...), min, max, nil
}

func parseBlastBounds(min, max *float64) (*float64, *float64, error) {
	if min != nil && max != nil && *min > *max {
		return nil, nil, fmt.Errorf("min_blast_radius %v is above max_blast_radius %v", *min, *max)
	}
	return min, max, nil
}

func parseWindow(sinceRaw, untilRaw, field string, allowed []string, def string) (*time.Time, *time.Time, string, error) {
	since, err := parseRFC3339(sinceRaw, "since")
	if err != nil {
		return nil, nil, "", err
	}
	until, err := parseRFC3339(untilRaw, "until")
	if err != nil {
		return nil, nil, "", err
	}
	if since != nil && until != nil && until.Before(*since) {
		return nil, nil, "", fmt.Errorf("until is before since")
	}
	field = strings.TrimSpace(field)
	if field == "" {
		field = def
	}
	ok := false
	for _, name := range allowed {
		if field == name {
			ok = true
		}
	}
	if !ok {
		return nil, nil, "", fmt.Errorf("invalid time_field %q", field)
	}
	return since, until, field, nil
}

func parseRFC3339(raw, name string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be RFC3339", name)
	}
	return &t, nil
}

func parseSort(raw string, allowed map[string]bool, fallback []sortKey) ([]sortKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	var out []sortKey
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		field, dir, ok := strings.Cut(part, ":")
		if !ok || (dir != "asc" && dir != "desc") || !allowed[field] {
			return nil, fmt.Errorf("invalid sort %q", part)
		}
		out = append(out, sortKey{field: field, desc: dir == "desc"})
	}
	return out, nil
}

func parseFields(fields []string, allowed map[string]bool) ([]string, error) {
	for _, field := range fields {
		if !allowed[field] {
			return nil, fmt.Errorf("unknown field %q", field)
		}
	}
	return append([]string(nil), fields...), nil
}

func matchIssue(iss issue.Issue, q query) bool {
	if iss.Status == issue.StatusClosed || iss.Status == issue.StatusMerged {
		return false
	}
	if q.status == "closed" || (q.status == "open" && iss.Status != issue.StatusOpen) {
		return false
	}
	if !anyString(q.service, iss.Key.Service) || !eq(q.workspace, iss.Workspace) || !eq(q.cluster, iss.Cluster) {
		return false
	}
	if len(q.severity) > 0 && !anyString(q.severity, string(iss.Severity)) {
		return false
	}
	if q.hasMin && issue.Rank(iss.Severity) < issue.Rank(q.minSeverity) {
		return false
	}
	if !tierOK(iss.Service.TierKnown, iss.Service.Tier, q) || !blastOK(iss.Service.BlastKnown, iss.Service.Blast, q) {
		return false
	}
	when := iss.Updated
	if q.timeField == "opened" {
		when = iss.Created
	}
	return inWindow(when, q.since, q.until)
}

func matchEvent(rec observe.EventRecord, q query, in eventArgs) bool {
	if uid := strings.TrimSpace(in.UID); uid != "" {
		return rec.UID == uid
	}
	if name := strings.TrimSpace(in.EventName); name != "" {
		return rec.Name == name
	}
	if !anyString(q.service, rec.Service) || !anyString(q.reason, rec.Reason) || !anyString(q.namespace, rec.Namespace) || !anyString(q.outcome, rec.Outcome) {
		return false
	}
	if !eq(q.workspace, rec.Workspace) || !eq(q.cluster, rec.Cluster) {
		return false
	}
	when := rec.LastSeen
	if q.timeField == "first_seen" {
		when = rec.FirstSeen
	}
	return inWindow(when, q.since, q.until)
}

func matchService(item serviceItem, rec observe.ServiceRecord, q query, in serviceArgs) bool {
	if name := strings.TrimSpace(in.Name); name != "" && rec.Name != name {
		return false
	}
	if qn := strings.TrimSpace(in.QN); qn != "" && rec.QN != qn {
		return false
	}
	if strings.TrimSpace(in.Name) != "" || strings.TrimSpace(in.QN) != "" {
		return true
	}
	if !anyString(q.service, rec.Name) || !anyString(q.team, rec.Team) || !eq(q.cluster, rec.Cluster) {
		return false
	}
	if !tierOK(rec.TierKnown, rec.Tier, q) || !blastOK(rec.BlastKnown, rec.Blast, q) {
		return false
	}
	if q.open != nil && (*q.open != (item.OpenIssueCount > 0)) {
		return false
	}
	return inWindow(rec.Resolved, q.since, q.until)
}

func anyString(list []string, value string) bool {
	if len(list) == 0 {
		return true
	}
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func eq(want, got string) bool {
	return want == "" || want == got
}

func tierOK(known bool, tier int, q query) bool {
	filtered := len(q.tiers) > 0 || q.minTier != nil || q.maxTier != nil
	if !filtered {
		return true
	}
	if !known {
		return false
	}
	if len(q.tiers) > 0 {
		found := false
		for _, item := range q.tiers {
			if item == tier {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if q.minTier != nil && tier < *q.minTier {
		return false
	}
	if q.maxTier != nil && tier > *q.maxTier {
		return false
	}
	return true
}

func blastOK(known bool, blast float64, q query) bool {
	if q.minBlast == nil && q.maxBlast == nil {
		return true
	}
	if !known {
		return false
	}
	if q.minBlast != nil && blast < *q.minBlast {
		return false
	}
	if q.maxBlast != nil && blast > *q.maxBlast {
		return false
	}
	return true
}

func inWindow(t time.Time, since, until *time.Time) bool {
	if since == nil && until == nil {
		return true
	}
	if t.IsZero() {
		return false
	}
	if since != nil && t.Before(*since) {
		return false
	}
	if until != nil && t.After(*until) {
		return false
	}
	return true
}

func newIssueItem(iss issue.Issue) issueItem {
	item := issueItem{
		IssueID: iss.ID, Process: iss.Process, IssueRef: iss.Ref(),
		Workspace: iss.Workspace, Cluster: iss.Cluster, Service: iss.Key.Service,
		Severity: string(iss.Severity), StartingSeverity: string(iss.StartingSeverity),
		Status: iss.Status, EventCount: len(iss.Events), Memory: iss.Memory,
		Team: iss.Service.Team, FirstSeen: rfc3339(iss.Created), LastSeen: rfc3339(iss.Updated),
		Changed: rfc3339(iss.Changed),
		Events:  []issueEvent{},
	}
	var max int32
	for _, ev := range iss.Events {
		if ev.Count > max {
			max = ev.Count
		}
		item.Events = append(item.Events, issueEvent{
			UID: ev.EventUID, ResourceVersion: ev.ResourceVersion, EventName: ev.EventName,
			Reason: ev.Reason, Note: ev.Note, SeriesCount: ev.Count, At: rfc3339(ev.At),
		})
	}
	item.SeriesCount = max
	if iss.Service.TierKnown {
		tier := iss.Service.Tier
		item.Tier = &tier
	}
	if iss.Service.BlastKnown {
		blast := iss.Service.Blast
		item.BlastRadius = &blast
	}
	if iss.Decision.State != "" {
		view := decisionView{
			State: iss.Decision.State, Generation: iss.Decision.Generation,
			Model: iss.Decision.Model, Fallback: iss.Decision.Fallback,
		}
		if iss.Decision.Verdict != "" {
			view.Verdict = string(iss.Decision.Verdict)
		}
		if iss.Decision.Probability.OK {
			value := iss.Decision.Probability.Value
			view.Probability = &value
		}
		if iss.Decision.Confidence.OK {
			value := iss.Decision.Confidence.Value
			view.Confidence = &value
		}
		item.Decision = &view
	}
	return item
}

func newEventItem(rec observe.EventRecord) eventItem {
	return eventItem{
		UID: rec.UID, ResourceVersion: rec.ResourceVersion, Namespace: rec.Namespace,
		EventName: rec.Name, Reason: rec.Reason, Message: rec.Message,
		InvolvedKind: rec.InvolvedKind, InvolvedNamespace: rec.InvolvedNamespace, InvolvedName: rec.InvolvedName,
		SeriesCount: rec.SeriesCount, SuppressedCallbacks: rec.SuppressedCallbacks,
		Service: rec.Service, Outcome: rec.Outcome, Memory: rec.Memory,
		Workspace: rec.Workspace, Cluster: rec.Cluster,
		FirstSeen: rfc3339(rec.FirstSeen), LastSeen: rfc3339(rec.LastSeen),
	}
}

func openCounts(src IssueSource) map[string]int {
	out := map[string]int{}
	if src == nil {
		return out
	}
	for _, iss := range src.List() {
		if iss.Status == issue.StatusClosed || iss.Status == issue.StatusMerged {
			continue
		}
		out[iss.Cluster+"\x00"+issue.ServiceName(iss)]++
	}
	return out
}

func lessIssue(a, b issueItem, keys []sortKey) bool {
	for _, key := range keys {
		n := 0
		switch key.field {
		case "severity":
			n = issue.Rank(issue.Severity(a.Severity)) - issue.Rank(issue.Severity(b.Severity))
		case "last_seen":
			n = strings.Compare(a.LastSeen, b.LastSeen)
		case "opened":
			n = strings.Compare(a.FirstSeen, b.FirstSeen)
		case "issue_id":
			n = strings.Compare(a.IssueID, b.IssueID)
		case "service":
			n = strings.Compare(a.Service, b.Service)
		}
		if key.desc {
			n = -n
		}
		if n != 0 {
			return n < 0
		}
	}
	return a.IssueID < b.IssueID
}

func lessEvent(a, b eventItem, keys []sortKey) bool {
	for _, key := range keys {
		n := 0
		switch key.field {
		case "last_seen":
			n = strings.Compare(a.LastSeen, b.LastSeen)
		case "first_seen":
			n = strings.Compare(a.FirstSeen, b.FirstSeen)
		case "series_count":
			n = int(a.SeriesCount - b.SeriesCount)
		case "reason":
			n = strings.Compare(a.Reason, b.Reason)
		case "service":
			n = strings.Compare(a.Service, b.Service)
		case "uid":
			n = strings.Compare(a.UID, b.UID)
		}
		if key.desc {
			n = -n
		}
		if n != 0 {
			return n < 0
		}
	}
	return a.UID < b.UID
}

func lessService(a, b serviceItem, keys []sortKey) bool {
	for _, key := range keys {
		n := 0
		switch key.field {
		case "name":
			n = strings.Compare(a.Name, b.Name)
		case "last_resolved":
			n = strings.Compare(a.LastResolved, b.LastResolved)
		case "blast_radius":
			n = cmpOptional(a.BlastRadius, b.BlastRadius, key.desc)
		case "tier":
			n = cmpOptionalInt(a.Tier, b.Tier, key.desc)
		case "open_issue_count":
			n = a.OpenIssueCount - b.OpenIssueCount
			if key.desc {
				n = -n
			}
		}
		if key.field != "blast_radius" && key.field != "tier" && key.field != "open_issue_count" && key.desc {
			n = -n
		}
		if n != 0 {
			return n < 0
		}
	}
	return a.Name < b.Name
}

func cmpOptional(a, b *float64, desc bool) int {
	if a == nil || b == nil {
		if a == nil && b == nil {
			return 0
		}
		if a == nil {
			return 1
		}
		return -1
	}
	n := 0
	switch {
	case *a < *b:
		n = -1
	case *a > *b:
		n = 1
	}
	if desc {
		n = -n
	}
	return n
}

func cmpOptionalInt(a, b *int, desc bool) int {
	if a == nil || b == nil {
		if a == nil && b == nil {
			return 0
		}
		if a == nil {
			return 1
		}
		return -1
	}
	n := *a - *b
	if desc {
		n = -n
	}
	return n
}

type healthArgs struct{}

type healthOut struct {
	Status  string           `json:"status"`
	Records []map[string]any `json:"records"`
	Note    string           `json:"note,omitempty"`
	Live    map[string]any   `json:"live,omitempty"`
}

func (s *Server) getHealth(_ context.Context, _ *mcp.CallToolRequest, _ healthArgs) (*mcp.CallToolResult, healthOut, error) {
	live := liveIssues(nil)
	if s != nil {
		live = liveIssues(s.src.Issues)
	}
	if s == nil || s.src.Health == nil {
		return nil, healthOut{Status: "unavailable", Records: []map[string]any{}, Note: "reflection health is not configured", Live: live}, nil
	}
	status, records, note := s.src.Health.Health()
	if records == nil {
		records = []map[string]any{}
	}
	if status == "" {
		status = "unavailable"
	}
	return nil, healthOut{Status: status, Records: records, Note: note, Live: live}, nil
}

func (s *Server) getUsage(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, usage.Snapshot, error) {
	if s == nil || s.src.Usage == nil {
		return nil, usage.Snapshot{Note: "usage tracking is not configured", PriceTable: usage.PriceTable, Source: "unavailable", Models: []usage.ModelSnap{}, Capped: []usage.CapEvent{}}, nil
	}
	return nil, s.src.Usage.Snapshot(), nil
}

func liveIssues(src IssueSource) map[string]any {
	if src == nil {
		return map[string]any{"status": "unknown"}
	}
	counts := map[string]int{"critical": 0, "warning": 0, "info": 0}
	var changed time.Time
	open := 0
	for _, iss := range src.List() {
		if iss.Status == issue.StatusClosed || iss.Status == issue.StatusMerged {
			continue
		}
		open++
		if _, ok := counts[string(iss.Severity)]; ok {
			counts[string(iss.Severity)]++
		}
		if iss.Changed.After(changed) {
			changed = iss.Changed
		}
	}
	out := map[string]any{
		"status": "known", "open": open,
		"critical": counts["critical"], "warning": counts["warning"], "info": counts["info"],
	}
	if !changed.IsZero() {
		out["changed"] = changed.UTC().Format(time.RFC3339)
	}
	return out
}

func cutPage[T any](items []T, limit, offset int) ([]T, int, int, error) {
	if limit < 0 || offset < 0 {
		return nil, 0, 0, fmt.Errorf("limit and offset must be >= 0")
	}
	if limit == 0 {
		limit = pageDefault
	}
	if limit > pageMax {
		return nil, 0, 0, fmt.Errorf("limit must be <= %d", pageMax)
	}
	total := len(items)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := append([]T(nil), items[offset:end]...)
	next := 0
	if end < total {
		next = end
	}
	return page, total, next, nil
}

func projectAll[T any](items []T, fields []string, allowed map[string]bool) ([]map[string]any, error) {
	if items == nil {
		items = []T{}
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		var flat map[string]any
		if err := json.Unmarshal(raw, &flat); err != nil {
			return nil, err
		}
		if len(fields) == 0 {
			out = append(out, flat)
			continue
		}
		kept := map[string]any{}
		for _, field := range fields {
			if !allowed[field] {
				return nil, fmt.Errorf("unknown field %q", field)
			}
			if value, ok := flat[field]; ok {
				kept[field] = value
			}
		}
		out = append(out, kept)
	}
	return out, nil
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
