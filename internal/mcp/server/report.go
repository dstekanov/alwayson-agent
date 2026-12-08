package server

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/predict"
)

type ruleReport struct {
	Rules []ruleRow `json:"rules"`
	Note  string    `json:"note,omitempty"`
}

type ruleRow struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Status    string `json:"status"`
	Workspace string `json:"workspace,omitempty"`
	Service   string `json:"service,omitempty"`
	Reason    string `json:"event_reason,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Hits      int    `json:"hits"`
	Expires   string `json:"expires,omitempty"`
	Why       string `json:"reason,omitempty"`
}

type predictionReport struct {
	Predictions []predictionRow `json:"predictions"`
	Note        string          `json:"note,omitempty"`
}

type predictionRow struct {
	ID          string   `json:"id"`
	Service     string   `json:"service"`
	Reason      string   `json:"reason"`
	Observed    int      `json:"observed"`
	Basis       string   `json:"basis"`
	Likelihood  string   `json:"likelihood"`
	Status      string   `json:"status"`
	Horizon     string   `json:"horizon,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
	ConfirmedBy string   `json:"confirmed_by_issue,omitempty"`
}

func (s *Server) getRules(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ruleReport, error) {
	if s.src.Rules == nil {
		return nil, ruleReport{Rules: []ruleRow{}, Note: "temporary rules are off"}, nil
	}
	rows := s.src.Rules.Report(s.src.Workspace)
	out := ruleReport{Rules: []ruleRow{}, Note: "operator rules only"}
	for _, rule := range rows {
		out.Rules = append(out.Rules, ruleRow{
			ID: rule.ID, Action: rule.Action, Status: rule.Status, Workspace: rule.Workspace,
			Service: rule.Match.Service, Reason: rule.Match.EventReason, Namespace: rule.Match.Namespace,
			Hits: rule.Hits, Expires: rule.Expires.UTC().Format(time.RFC3339), Why: rule.Reason,
		})
	}
	return nil, out, nil
}

func (s *Server) getPredictions(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, predictionReport, error) {
	if s.src.Predictions == nil {
		return nil, predictionReport{Predictions: []predictionRow{}, Note: "no prediction source is configured"}, nil
	}
	now := time.Now()
	if s.src.Now != nil {
		now = s.src.Now()
	}
	out := predictionReport{Predictions: []predictionRow{}, Note: "observed recurrence; likelihood is unknown; a prediction does not open an issue"}
	for _, rec := range s.src.Predictions.List(s.src.Workspace, s.src.Cluster, now) {
		row := predictionRow{
			ID: rec.ID, Service: rec.Service, Reason: rec.Reason, Observed: rec.Observed,
			Basis: rec.Basis, Likelihood: rec.Likelihood, Status: rec.Status, Horizon: rec.Horizon,
			Evidence: append([]string(nil), rec.Evidence...),
		}
		if rec.Status == predict.StatusActive {
			row.ConfirmedBy = confirmPrediction(rec, s.src.Issues)
		}
		out.Predictions = append(out.Predictions, row)
	}
	return nil, out, nil
}

func confirmPrediction(rec predict.Record, src IssueSource) string {
	if src == nil {
		return ""
	}
	for _, iss := range src.List() {
		if iss.Status == issue.StatusOpen && iss.Workspace == rec.Workspace && iss.Cluster == rec.Cluster && iss.Key.Service == rec.Service && iss.Key.Reason == rec.Reason {
			return iss.Ref()
		}
	}
	return ""
}
