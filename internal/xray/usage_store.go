package xray

import (
	"context"
	"strings"

	"github.com/dstekanov/alwayson-learn/internal/usage"
)

// UsageMemory stores usage snapshots. ForgetUsage deletes one verified usage
// note. It does not forget any other kind of note.
type UsageMemory struct {
	Client *Client
}

// SearchUsage reads one attribute selection. The query is the attribute value
// because search_graph requires a query. Completeness is the server's selected
// count, not a guess from a short page. limit is clamped to the v2.12.0
// selection cap of 100. A larger cap is not requested.
func (m UsageMemory) SearchUsage(ctx context.Context, attr string, limit int) (usage.Page, error) {
	if m.Client == nil {
		return usage.Page{}, errNoClient
	}
	attr = strings.TrimSpace(attr)
	if attr == "" {
		return usage.Page{}, errString("usage search attribute is empty")
	}
	if limit <= 0 || limit > usageSelectionLimit {
		limit = usageSelectionLimit
	}
	if err := m.Client.Discover(ctx); err != nil {
		return usage.Page{}, err
	}
	query := attr
	if _, value, ok := strings.Cut(attr, "="); ok && strings.TrimSpace(value) != "" {
		query = value
	}
	body, err := m.Client.callOnce(ctx, toolSearch, map[string]any{
		"query": query,
		"map":   m.Client.memory,
		"kind":  "Memory",
		"attr":  attr,
		"limit": limit,
	})
	if err != nil {
		return usage.Page{}, err
	}
	hits := hitsFrom(body)
	selected, selectedKnown := intField(body, "selected")
	if count, ok := intField(body, "count"); ok && count != len(hits) {
		return usage.Page{}, errString("usage search count does not match the result list")
	}
	notes := make([]usage.Note, 0, len(hits))
	for _, hit := range hits {
		if hit.QN == "" || !strings.HasPrefix(hit.QN, m.Client.memory+"//") {
			return usage.Page{}, errString("usage search hit is outside the memory map")
		}
		node, nerr := m.Client.callOnce(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return usage.Page{}, nerr
		}
		note := noteFromFullNode(node)
		if note.QN == "" {
			note.QN = hit.QN
		}
		if note.QN != hit.QN {
			return usage.Page{}, errString("usage node qn does not match the search hit")
		}
		notes = append(notes, usage.Note{QN: note.QN, Text: note.Text, Attrs: note.Attrs})
	}
	return usage.Page{
		Notes: notes, Selected: selected, Returned: len(hits), SelectedKnown: selectedKnown,
	}, nil
}

// RememberUsage writes one snapshot and returns its qn. It does not forget.
func (m UsageMemory) RememberUsage(ctx context.Context, text, title, attrs string) (string, error) {
	if m.Client == nil {
		return "", errNoClient
	}
	got, err := m.Client.RememberOnce(ctx, text, title, attrs)
	if err != nil {
		return "", err
	}
	if got.QN == "" {
		return "", errString("remember did not return a qn")
	}
	return got.QN, nil
}

// ForgetUsage deletes one usage note after the client reads it back.
func (m UsageMemory) ForgetUsage(ctx context.Context, qn, usageKey string) error {
	if m.Client == nil {
		return errNoClient
	}
	return m.Client.ForgetUsageNote(ctx, qn, usageKey)
}

const usageSelectionLimit = 100

var errNoClient = errString("x-ray client is not configured")

type errString string

func (e errString) Error() string { return string(e) }

func intField(body map[string]any, key string) (int, bool) {
	switch n := body[key].(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}
