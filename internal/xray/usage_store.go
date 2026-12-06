package xray

import (
	"context"
	"strings"

	"github.com/dstekanov/alwayson-learn/internal/usage"
)

const usageSearchLimit = 50

// UsageMemory is the add-only usage snapshot store. It does not call forget.
type UsageMemory struct {
	Client *Client
}

// SearchUsage reads type=usage notes. complete is false when the page is full.
func (m UsageMemory) SearchUsage(ctx context.Context, limit int) ([]usage.Note, bool, error) {
	if m.Client == nil {
		return nil, false, errNoClient
	}
	if limit <= 0 || limit > usageSearchLimit {
		limit = usageSearchLimit
	}
	if err := m.Client.Discover(ctx); err != nil {
		return nil, false, err
	}
	body, err := m.Client.callOnce(ctx, toolSearch, map[string]any{
		"query": "usage",
		"map":   m.Client.memory,
		"kind":  "Memory",
		"attr":  "type=usage",
		"limit": limit,
	})
	if err != nil {
		return nil, false, err
	}
	hits := hitsFrom(body)
	complete := len(hits) < limit
	out := make([]usage.Note, 0, len(hits))
	for _, hit := range hits {
		if hit.QN == "" || !strings.HasPrefix(hit.QN, m.Client.memory+"//") {
			continue
		}
		node, nerr := m.Client.callOnce(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return nil, false, nerr
		}
		note := noteFromFullNode(node)
		if note.Attrs["type"] != "usage" {
			continue
		}
		out = append(out, usage.Note{Text: note.Text, Attrs: note.Attrs})
	}
	return out, complete, nil
}

// RememberUsage writes one snapshot. It does not look up, replace, or forget.
func (m UsageMemory) RememberUsage(ctx context.Context, text, title, attrs string) error {
	if m.Client == nil {
		return errNoClient
	}
	_, err := m.Client.RememberOnce(ctx, text, title, attrs)
	return err
}

var errNoClient = errString("x-ray client is not configured")

type errString string

func (e errString) Error() string { return string(e) }
