package analyzer

import (
	"fmt"
	"strings"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func factText(s controller.Summary, svc *xray.Service) string {
	target := strings.TrimSpace(s.InvolvedKind + " " + s.InvolvedNamespace + "/" + s.InvolvedName)
	text := "Observed Warning " + s.Reason + " on " + target + ". The cluster event said: " + s.Message + "."
	if svc == nil || svc.Name == "" {
		return text + " The catalog has no service node for this object."
	}
	text += " The catalog names this object " + svc.Name + "."
	if !svc.BlastKnown {
		return text + " Blast radius is unknown."
	}
	return text
}

func factAttrs(workspace, cluster string, s controller.Summary, svc *xray.Service) (string, error) {
	pairs := [][2]string{
		{"workspace", workspace},
		{"cluster", cluster},
		{"evidence", s.EventUID},
		{"type", "event"},
	}
	if svc != nil && svc.Name != "" {
		pairs = append(pairs, [2]string{"about", svc.Name})
	}
	return xray.FormatAttrs(pairs)
}

func issueText(iss issue.Issue, uid string, factStored bool) string {
	text := fmt.Sprintf(
		"Issue %s is open for service %s, reason %s, on %s %s/%s. Starting severity is %s. Process %s. Evidence uid is %s.",
		iss.ID, iss.Key.Service, iss.Key.Reason, iss.Key.InvolvedKind, iss.Key.InvolvedNamespace, iss.Key.InvolvedName,
		iss.StartingSeverity, iss.Process, uid,
	)
	if factStored {
		return text + " The observed fact note for this uid is in the session map."
	}
	return text + " The observed fact note for this uid was not stored."
}

func issueAttrs(iss issue.Issue, uid string) (string, error) {
	pairs := [][2]string{
		{"type", "issue"},
		{"issue_id", iss.ID},
		{"process", iss.Process},
		{"issue_ref", iss.Ref()},
		{"workspace", iss.Workspace},
		{"cluster", iss.Cluster},
		{"issue_evidence", uid},
		{"status", issue.StatusOpen},
		{"severity", string(iss.Severity)},
		{"starting_severity", string(iss.StartingSeverity)},
	}
	pairs = optionalAttr(pairs, "reason", iss.Key.Reason)
	pairs = optionalAttr(pairs, "involved_kind", iss.Key.InvolvedKind)
	pairs = optionalAttr(pairs, "involved_namespace", iss.Key.InvolvedNamespace)
	pairs = optionalAttr(pairs, "involved_name", iss.Key.InvolvedName)
	return xray.FormatAttrs(pairs)
}

func optionalAttr(pairs [][2]string, key, value string) [][2]string {
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "=,") {
		return pairs
	}
	return append(pairs, [2]string{key, value})
}
