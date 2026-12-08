package server

import (
	"time"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/predict"
	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

// Sources are the read-only records the MCP tools can show.
// A nil source makes that tool return an empty list and a note.
type Sources struct {
	Issues      IssueSource
	Events      EventSource
	Services    ServiceSource
	Catalog     CatalogSource
	Health      HealthSource
	Usage       *usage.Tracker
	Rules       *rules.Store
	Predictions *predict.Baseline
	Workspace   string
	Cluster     string
	Now         func() time.Time
}

// CatalogSource is the full service graph. A nil source leaves get_services
// on the process cache. A loaded snapshot, including an empty one, is the
// catalog those tools read.
type CatalogSource interface {
	Snapshot() catalog.Snapshot
}

// HealthSource is the reflection record. A nil source reports unavailable.
type HealthSource interface {
	Health() (status string, records []map[string]any, note string)
}

// IssueSource is the process issue store.
type IssueSource interface {
	Get(id string) (issue.Issue, bool)
	List() []issue.Issue
}

// EventSource is the bounded evidence buffer.
type EventSource interface {
	List() []observe.EventRecord
}

// ServiceSource is the verified catalog cache.
type ServiceSource interface {
	List() []observe.ServiceRecord
}

type issueArgs struct {
	IssueID     string   `json:"issue_id,omitempty" jsonschema:"exact issue id; ignores list filters"`
	Status      string   `json:"status,omitempty" jsonschema:"open, closed, or any. Default open"`
	Service     []string `json:"service,omitempty" jsonschema:"exact service names; any match is kept"`
	Severity    []string `json:"severity,omitempty" jsonschema:"info, warning, or critical"`
	MinSeverity string   `json:"min_severity,omitempty" jsonschema:"minimum severity: info, warning, or critical"`
	Tier        []int    `json:"tier,omitempty" jsonschema:"exact tiers; unknown tier is excluded"`
	MinTier     *int     `json:"min_tier,omitempty" jsonschema:"minimum tier, inclusive"`
	MaxTier     *int     `json:"max_tier,omitempty" jsonschema:"maximum tier, inclusive"`
	Workspace   string   `json:"workspace,omitempty" jsonschema:"exact workspace"`
	Cluster     string   `json:"cluster,omitempty" jsonschema:"exact API server address"`
	Since       string   `json:"since,omitempty" jsonschema:"inclusive RFC3339 lower bound"`
	Until       string   `json:"until,omitempty" jsonschema:"inclusive RFC3339 upper bound"`
	TimeField   string   `json:"time_field,omitempty" jsonschema:"opened or last_seen; default last_seen"`
	MinBlast    *float64 `json:"min_blast_radius,omitempty" jsonschema:"inclusive; unknown blast is excluded"`
	MaxBlast    *float64 `json:"max_blast_radius,omitempty" jsonschema:"inclusive; unknown blast is excluded"`
	Sort        string   `json:"sort,omitempty" jsonschema:"field:asc or field:desc, comma separated"`
	Limit       int      `json:"limit,omitempty" jsonschema:"default 50, maximum 100"`
	Offset      int      `json:"offset,omitempty" jsonschema:"zero based page offset"`
	Fields      []string `json:"fields,omitempty" jsonschema:"projection; unknown names are rejected"`
}

type issueOut struct {
	Issues     []map[string]any `json:"issues"`
	Total      int              `json:"total"`
	NextOffset int              `json:"next_offset,omitempty"`
	Note       string           `json:"note,omitempty"`
}

type issueItem struct {
	IssueID          string        `json:"issue_id,omitempty"`
	Process          string        `json:"process,omitempty"`
	IssueRef         string        `json:"issue_ref,omitempty"`
	Workspace        string        `json:"workspace,omitempty"`
	Cluster          string        `json:"cluster,omitempty"`
	Service          string        `json:"service,omitempty"`
	Severity         string        `json:"severity,omitempty"`
	StartingSeverity string        `json:"starting_severity,omitempty"`
	Status           string        `json:"status,omitempty"`
	SeriesCount      int32         `json:"series_count,omitempty"`
	EventCount       int           `json:"event_count,omitempty"`
	FirstSeen        string        `json:"first_seen,omitempty"`
	LastSeen         string        `json:"last_seen,omitempty"`
	Changed          string        `json:"changed,omitempty"`
	Memory           string        `json:"memory,omitempty"`
	Tier             *int          `json:"tier,omitempty"`
	Team             string        `json:"team,omitempty"`
	BlastRadius      *float64      `json:"blast_radius,omitempty"`
	Events           []issueEvent  `json:"events,omitempty"`
	Decision         *decisionView `json:"decision,omitempty"`
}

type decisionView struct {
	State       string   `json:"state,omitempty"`
	Generation  uint64   `json:"generation,omitempty"`
	Verdict     string   `json:"verdict,omitempty"`
	Probability *float64 `json:"probability,omitempty"`
	Confidence  *float64 `json:"confidence,omitempty"`
	Model       string   `json:"model,omitempty"`
	Fallback    string   `json:"fallback,omitempty"`
}

type issueEvent struct {
	UID             string `json:"uid,omitempty"`
	ResourceVersion string `json:"resource_version,omitempty"`
	EventName       string `json:"event_name,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Note            string `json:"note,omitempty"`
	SeriesCount     int32  `json:"series_count,omitempty"`
	At              string `json:"at,omitempty"`
}

type eventArgs struct {
	UID       string   `json:"uid,omitempty" jsonschema:"exact event UID; ignores list filters"`
	EventName string   `json:"event_name,omitempty" jsonschema:"exact event name; ignores list filters"`
	Service   []string `json:"service,omitempty" jsonschema:"exact service names"`
	Reason    []string `json:"reason,omitempty" jsonschema:"exact reasons"`
	Namespace []string `json:"namespace,omitempty" jsonschema:"exact event namespaces"`
	Outcome   []string `json:"outcome,omitempty" jsonschema:"exact outcomes, including issue:id"`
	Workspace string   `json:"workspace,omitempty" jsonschema:"exact workspace"`
	Cluster   string   `json:"cluster,omitempty" jsonschema:"exact API server address"`
	Since     string   `json:"since,omitempty" jsonschema:"inclusive RFC3339 lower bound"`
	Until     string   `json:"until,omitempty" jsonschema:"inclusive RFC3339 upper bound"`
	TimeField string   `json:"time_field,omitempty" jsonschema:"first_seen or last_seen; default last_seen"`
	Sort      string   `json:"sort,omitempty" jsonschema:"field:asc or field:desc, comma separated"`
	Limit     int      `json:"limit,omitempty" jsonschema:"default 50, maximum 100"`
	Offset    int      `json:"offset,omitempty" jsonschema:"zero based page offset"`
	Fields    []string `json:"fields,omitempty" jsonschema:"projection; unknown names are rejected"`
}

type eventOut struct {
	Events     []map[string]any `json:"events"`
	Total      int              `json:"total"`
	NextOffset int              `json:"next_offset,omitempty"`
	Note       string           `json:"note,omitempty"`
}

type eventItem struct {
	UID                 string `json:"uid,omitempty"`
	ResourceVersion     string `json:"resource_version,omitempty"`
	Namespace           string `json:"namespace,omitempty"`
	EventName           string `json:"event_name,omitempty"`
	Reason              string `json:"reason,omitempty"`
	Message             string `json:"message,omitempty"`
	InvolvedKind        string `json:"involved_kind,omitempty"`
	InvolvedNamespace   string `json:"involved_namespace,omitempty"`
	InvolvedName        string `json:"involved_name,omitempty"`
	SeriesCount         int32  `json:"series_count,omitempty"`
	SuppressedCallbacks int    `json:"suppressed_callbacks,omitempty"`
	Service             string `json:"service,omitempty"`
	Outcome             string `json:"outcome,omitempty"`
	Memory              string `json:"memory,omitempty"`
	Workspace           string `json:"workspace,omitempty"`
	Cluster             string `json:"cluster,omitempty"`
	FirstSeen           string `json:"first_seen,omitempty"`
	LastSeen            string `json:"last_seen,omitempty"`
}

type serviceArgs struct {
	Name          string   `json:"name,omitempty" jsonschema:"exact service name; ignores list filters"`
	QN            string   `json:"qn,omitempty" jsonschema:"exact catalog qn; ignores list filters"`
	Service       []string `json:"service,omitempty" jsonschema:"exact service names"`
	Tier          []int    `json:"tier,omitempty" jsonschema:"exact tiers; unknown tier is excluded"`
	MinTier       *int     `json:"min_tier,omitempty" jsonschema:"minimum tier, inclusive"`
	MaxTier       *int     `json:"max_tier,omitempty" jsonschema:"maximum tier, inclusive"`
	Team          []string `json:"team,omitempty" jsonschema:"exact teams"`
	MinBlast      *float64 `json:"min_blast_radius,omitempty" jsonschema:"inclusive; unknown blast is excluded"`
	MaxBlast      *float64 `json:"max_blast_radius,omitempty" jsonschema:"inclusive; unknown blast is excluded"`
	HasOpenIssues *bool    `json:"has_open_issues,omitempty" jsonschema:"true keeps services with an open issue"`
	Cluster       string   `json:"cluster,omitempty" jsonschema:"exact API server address"`
	Since         string   `json:"since,omitempty" jsonschema:"inclusive RFC3339 lower bound on last_resolved"`
	Until         string   `json:"until,omitempty" jsonschema:"inclusive RFC3339 upper bound on last_resolved"`
	TimeField     string   `json:"time_field,omitempty" jsonschema:"last_resolved"`
	Sort          string   `json:"sort,omitempty" jsonschema:"field:asc or field:desc, comma separated"`
	Limit         int      `json:"limit,omitempty" jsonschema:"default 50, maximum 100"`
	Offset        int      `json:"offset,omitempty" jsonschema:"zero based page offset"`
	Fields        []string `json:"fields,omitempty" jsonschema:"projection; unknown names are rejected"`
}

type serviceOut struct {
	Services   []map[string]any `json:"services"`
	Total      int              `json:"total"`
	NextOffset int              `json:"next_offset,omitempty"`
	Note       string           `json:"note,omitempty"`
	Matches    []string         `json:"matches,omitempty"`
	Source     string           `json:"source,omitempty"`
	Stale      bool             `json:"stale,omitempty"`
}

type serviceItem struct {
	Name            string   `json:"name,omitempty"`
	QN              string   `json:"qn,omitempty"`
	Namespace       string   `json:"namespace,omitempty"`
	Domain          string   `json:"domain,omitempty"`
	Tier            *int     `json:"tier,omitempty"`
	Team            string   `json:"team,omitempty"`
	BlastRadius     *float64 `json:"blast_radius,omitempty"`
	Downstream      []string `json:"downstream"`
	Upstream        []string `json:"upstream"`
	DownstreamCount int      `json:"downstream_count"`
	UpstreamCount   int      `json:"upstream_count"`
	Dependents      int      `json:"dependents"`
	MissingEdges    int      `json:"missing_edges,omitempty"`
	OpenIssueCount  int      `json:"open_issue_count"`
	Cluster         string   `json:"cluster,omitempty"`
	Source          string   `json:"source,omitempty"`
	LastResolved    string   `json:"last_resolved,omitempty"`
}
