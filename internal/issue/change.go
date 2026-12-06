package issue

import "strings"

// ChangeKind is a material issue change. An event append is not one of these.
type ChangeKind string

const (
	ChangeOpened   ChangeKind = "open"
	ChangeClosed   ChangeKind = "close"
	ChangeMerged   ChangeKind = "merge"
	ChangeSeverity ChangeKind = "severity"
)

// ChangeEvent is emitted after the store lock is released.
type ChangeEvent struct {
	Workspace string
	IssueIDs  []string
	Kind      ChangeKind
	Severity  Severity
	From, To  Severity
}

// ChangeFunc is a listener. It must not be called with the store lock held.
type ChangeFunc func(ChangeEvent)

// BypassesGap reports a new warning or critical issue, or a rise to those ranks.
func (e ChangeEvent) BypassesGap() bool {
	switch e.Kind {
	case ChangeOpened:
		return IsHigh(e.Severity)
	case ChangeSeverity:
		return IsHigh(e.To) && Rank(e.To) > Rank(e.From)
	default:
		return false
	}
}

// ServiceName is the catalog service. An empty incident key uses Service.Name.
func ServiceName(iss Issue) string {
	if name := strings.TrimSpace(iss.Key.Service); name != "" {
		return name
	}
	if name := strings.TrimSpace(iss.Service.Name); name != "" {
		return name
	}
	return "(unknown)"
}
