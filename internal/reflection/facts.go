package reflection

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dstekanov/alwayson-learn/internal/issue"
)

// IssueFacts is the typed issue block. Source is "snapshot" at the start of
// a pass and "current" when a submit is checked.
type IssueFacts struct {
	Source     string         `json:"source"`
	Counts     map[string]int `json:"counts"`
	HighIDs    []string       `json:"high_ids"`
	Services   []string       `json:"services"`
	OpenIssues int            `json:"open_issues"`
}

// FactsFromIssues counts the open issues in the list. The list is already scoped.
func FactsFromIssues(source string, issues []issue.Issue) IssueFacts {
	counts := map[string]int{"critical": 0, "warning": 0, "info": 0}
	var high []string
	services := map[string]bool{}
	for _, iss := range issues {
		sev := string(iss.Severity)
		if _, ok := counts[sev]; ok {
			counts[sev]++
		}
		if issue.IsHigh(iss.Severity) {
			high = append(high, iss.ID)
		}
		services[issue.ServiceName(iss)] = true
	}
	sort.Strings(high)
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	if high == nil {
		high = []string{}
	}
	return IssueFacts{Source: source, Counts: counts, HighIDs: high, Services: names, OpenIssues: len(issues)}
}

func claimsHealthy(summary string, facts IssueFacts) bool {
	if facts.Counts["critical"]+facts.Counts["warning"] == 0 {
		return false
	}
	text := strings.ToLower(strings.Join(strings.Fields(summary), " "))
	phrases := []string{
		"currently healthy",
		"is healthy",
		"workspace is healthy",
		"no open issues",
		"no open issue",
		"without open issues",
		"no issues reported",
		"no warning events",
		"all clear",
		"no problems",
		"no incidents",
	}
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// DeterministicSummary is the truthful line used when a model claim is rejected twice.
func DeterministicSummary(issues []issue.Issue) string {
	facts := FactsFromIssues("current", issues)
	type group struct {
		name string
		ids  []string
	}
	bySev := map[issue.Severity]map[string]*group{}
	for _, iss := range issues {
		name := issue.ServiceName(iss)
		svcs := bySev[iss.Severity]
		if svcs == nil {
			svcs = map[string]*group{}
			bySev[iss.Severity] = svcs
		}
		g := svcs[name]
		if g == nil {
			g = &group{name: name}
			svcs[name] = g
		}
		g.ids = append(g.ids, iss.ID)
	}
	var parts []string
	for _, sev := range []issue.Severity{issue.Critical, issue.Warning, issue.Info} {
		n := facts.Counts[string(sev)]
		if n == 0 {
			continue
		}
		noun := "issue"
		if n != 1 {
			noun = "issues"
		}
		names := make([]string, 0, len(bySev[sev]))
		for name := range bySev[sev] {
			names = append(names, name)
		}
		sort.Strings(names)
		var where []string
		for _, name := range names {
			ids := append([]string(nil), bySev[sev][name].ids...)
			sort.Strings(ids)
			where = append(where, fmt.Sprintf("%s (%s)", name, strings.Join(ids, ", ")))
		}
		parts = append(parts, fmt.Sprintf("%d open %s %s on %s", n, sev, noun, strings.Join(where, " and ")))
	}
	if len(parts) == 0 {
		return "The workspace has no open issues."
	}
	label := "Attention"
	if facts.Counts["critical"]+facts.Counts["warning"] > 0 {
		label = "Degraded"
	}
	return label + ": " + strings.Join(parts, "; ") + "."
}
