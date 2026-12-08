// Package reflection is a scheduled workspace review.
//
// It is not a second per-issue decision. The decision client and its queue
// stay independent. A pass uses tools and ends in one submit_reflection.
//
// Counting, per pass:
//   - A turn is one model round. A transient 429, 503, or 504 is retried
//     once for that turn. The cap is 10 turns.
//   - A tool call other than submit_reflection counts toward the cap of 16.
//     A call past 16 is not dispatched. The pass still accepts a later
//     valid submit_reflection.
//
// The pass stops on that turn cap, the tool cap's refusal to dispatch,
// the pass timeout, cancellation, or a model error. There is no cumulative
// token, request, or dollar budget.
//
// Health status is derived in this order: unavailable, failed, degraded,
// stale, reviewed. The status is never "healthy".
package reflection

import (
	"context"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

const (
	maxTurnsDefault     = 10
	maxToolCallsDefault = 16
	// Published Gemini Developer API Standard rates for gemini-3.8-flash
	// through 31 December 2026. Output includes thinking tokens. The figure
	// is recorded on the pass. It is not a stop.
	inputUSDPer1M      = 0.75
	outputUSDPer1M     = 3.75
	maxProjectionBytes = 4096
	maxProjectionItems = 8
	maxStatementRunes  = 400
	maxMemoryAdds      = 3
	maxQueryRunes      = 200

	toolIssues      = "get_issues"
	toolEvents      = "get_events"
	toolServices    = "get_services"
	toolDeps        = "get_dependencies"
	toolSearch      = "search_memory"
	toolRecall      = "recall_memory"
	toolUsage       = "get_usage"
	toolHealth      = "get_health"
	toolListMemory  = "list_reflection_memory"
	toolPredictions = "get_predictions"
	toolRules       = "get_rules"
	toolSubmit      = "submit_reflection"

	statusUnavailable = "unavailable"
	statusFailed      = "failed"
	statusDegraded    = "degraded"
	statusStale       = "stale"
	statusReviewed    = "reviewed"

	writeNone      = "none"
	writeOK        = "ok"
	writePartial   = "partial"
	writeUncertain = "uncertain"
	writeFailed    = "failed"

	triggerScheduled   = "scheduled"
	triggerChange      = "change"
	triggerManual      = "manual"
	triggerIssueChange = "issue_change"
)

// Model is one tool-using conversation turn. Implementations do not call
// the Decisions API and do not change the requested model.
type Model interface {
	Generate(ctx context.Context, req Request) (Response, error)
}

// Request is one model turn. System and Turns already include tool results.
type Request struct {
	Model           string
	System          string
	Turns           []Turn
	Tools           []ToolDecl
	ForceTool       string
	MaxOutputTokens int32
	ThinkingBudget  int32
}

// Turn is one conversation item.
type Turn struct {
	Role    string
	Text    string
	Calls   []ToolCall
	Results []ToolResult
	Raw     any
}

// ToolDecl is a function the model may call.
type ToolDecl struct {
	Name        string
	Description string
	Schema      map[string]any
}

// ToolCall is one emitted call. Invalid and terminal calls count.
type ToolCall struct {
	ID   string
	Name string
	Args map[string]any
}

// ToolResult is data returned to the model. It is not an instruction.
type ToolResult struct {
	ID       string
	Name     string
	Response map[string]any
}

// Response is one model turn. Token fields are zero when the provider
// omitted usage. ReportedModel is informational. The next request still
// uses the configured model.
type Response struct {
	ReportedModel   string
	Text            string
	Calls           []ToolCall
	InputTokens     int
	OutputTokens    int
	UsageKnown      bool
	SplitKnown      bool
	CandidateTokens int
	ThinkingTokens  int
	Raw             any
}

// Memory is the existing x-ray adapter. RememberOnce is one attempt.
type Memory interface {
	SearchMemory(ctx context.Context, query, attr string, limit int) ([]xray.Note, error)
	Recall(ctx context.Context, query string, limit int) ([]xray.Note, error)
	RememberOnce(ctx context.Context, text, title, attrs string) (xray.Remembered, error)
}

type issueSource interface {
	List() []issue.Issue
}

type eventSource interface {
	List() []observe.EventRecord
}

type serviceSource interface {
	List() []observe.ServiceRecord
}

// dependencySource is the read-only service graph. The same walk backs MCP.
type dependencySource interface {
	Walk(name, qn, direction string, depth int) (catalog.Walk, error)
}

// submission is the submit_reflection payload. It follows the reference
// PassOutput. Unknown JSON fields are ignored. health_summary is required.
// Memory writes are applied separately and may be skipped.
type submission struct {
	HealthSummary string     `json:"health_summary"`
	Memory        []memoryOp `json:"memory,omitempty"`
	Messages      []any      `json:"messages,omitempty"`
	Risks         []any      `json:"risks,omitempty"`
	IssueActions  []any      `json:"issue_actions,omitempty"`
	Rules         []any      `json:"rules,omitempty"`
}

// memoryOp is one proposed memory update. Evidence accepts the reference
// string or a list of ids. add, replace, expire, and reject are applied to
// derived reflection notes. Raw events are not forgotten. check=evidence_open
// records that the cited ids were open; it does not prove the statement.
type memoryOp struct {
	Op         string `json:"op"`
	Key        string `json:"key,omitempty"`
	Target     string `json:"target,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Statement  string `json:"statement,omitempty"`
	Evidence   idList `json:"evidence,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Service    string `json:"service,omitempty"`
	Check      string `json:"check,omitempty"`
	Confidence string `json:"confidence,omitempty"`
}

// HealthRecord is the latest attempt and the last accepted summary.
type HealthRecord struct {
	Workspace          string
	Summary            string
	SummaryAt          time.Time
	AttemptedAt        time.Time
	Trigger            string
	Model              string
	ReportedModel      string
	PromptStatus       string
	PromptVersion      string
	PromptHash         string
	PromptSource       string
	Fingerprint        string
	OpenIssues         int
	Submitted          bool
	EvidenceOK         bool
	ToolError          bool
	SnapshotMoved      bool
	WriteState         string
	AttemptError       string
	ToolCalls          int
	Turns              int
	Requests           int
	InputTokens        int
	OutputTokens       int
	EstimatedCost      float64
	MemoryWritten      int
	MemoryUncertain    int
	MemoryFailed       int
	MemorySkipped      int
	MemoryNotAttempted int
	SummarySource      string
	Trajectory         []string
	Duration           time.Duration
}
