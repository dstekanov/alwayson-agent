package xray

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type graphHit struct {
	QN   string
	Kind string
}

func decodeResult(res *mcp.CallToolResult) (map[string]any, error) {
	if res == nil {
		return nil, fmt.Errorf("empty tool result")
	}
	if res.StructuredContent != nil {
		if body, ok := asMap(res.StructuredContent); ok {
			return body, nil
		}
	}
	text := strings.TrimSpace(resultText(res))
	if text == "" {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return map[string]any{"text": text}, nil
	}
	body, ok := asMap(value)
	if !ok {
		return map[string]any{"value": value}, nil
	}
	return body, nil
}

func resultText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, item := range res.Content {
		text, ok := item.(*mcp.TextContent)
		if ok && text != nil {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func asMap(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, false
		}
		var body map[string]any
		if json.Unmarshal(raw, &body) != nil {
			return nil, false
		}
		return body, true
	}
}

func stringField(body map[string]any, key string) string {
	if body == nil {
		return ""
	}
	switch typed := body[key].(type) {
	case string:
		return typed
	default:
		return ""
	}
}

func attrString(body map[string]any, key string) string {
	attrs := attrMap(body["attrs"])
	return attrs[key]
}

func attrMap(value any) map[string]string {
	raw, ok := value.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for key, item := range raw {
		switch typed := item.(type) {
		case string:
			out[key] = typed
		}
	}
	return out
}

func serviceFromNode(body map[string]any, involvedName string) (*Service, bool) {
	if body == nil {
		return nil, false
	}
	title := stringField(body, "title")
	qn := stringField(body, "qn")
	nodeName := title
	if nodeName == "" {
		nodeName = qnName(qn)
	}
	if nodeName != involvedName && qnName(qn) != involvedName {
		return nil, false
	}
	svc := &Service{
		Name:     involvedName,
		QN:       qn,
		Kind:     stringField(body, "kind"),
		Calls:    edgeNames(body["calls"]),
		CalledBy: edgeNames(body["called_by"]),
	}
	attrs := attrMap(body["attrs"])
	if tier, ok := atoiStrict(attrs["tier"]); ok {
		svc.Tier, svc.TierKnown = tier, true
	}
	svc.Team = strings.TrimSpace(attrs["team"])
	svc.Namespace = strings.TrimSpace(attrs["namespace"])
	svc.Domain = strings.TrimSpace(attrs["domain"])
	if blast, ok := parseBlast(attrs["blast_radius"]); ok {
		svc.Blast, svc.BlastKnown = blast, true
	}
	return svc, true
}

func catalogService(body map[string]any) (Service, bool) {
	name := stringField(body, "title")
	qn := stringField(body, "qn")
	if name == "" {
		name = qnName(qn)
	}
	if name == "" {
		return Service{}, false
	}
	svc, ok := serviceFromNode(body, name)
	if !ok || svc == nil {
		return Service{}, false
	}
	return *svc, true
}

func qnName(qn string) string {
	if i := strings.LastIndex(qn, "::"); i >= 0 && i+2 < len(qn) {
		return qn[i+2:]
	}
	return ""
}

func edgeNames(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			continue
		}
		name := qnName(text)
		if name == "" {
			name = text
		}
		out = append(out, name)
	}
	return out
}

func atoiStrict(value string) (int, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return n, true
}

// parseBlast accepts a finite radius in [0, 1].
// Empty, non-numeric, NaN, infinity, negative, and values above 1 stay unknown.
// A value such as 40 is not rescaled into 0.40.
func parseBlast(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1 {
		return 0, false
	}
	return n, true
}

func hitsFrom(body map[string]any) []graphHit {
	raw, ok := body["results"].([]any)
	if !ok {
		return nil
	}
	out := make([]graphHit, 0, len(raw))
	for _, item := range raw {
		hit, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, graphHit{QN: stringField(hit, "qn"), Kind: stringField(hit, "kind")})
	}
	return out
}

func noteFromNode(body map[string]any) Note {
	text := stringField(body, "text")
	if text == "" {
		text = stringField(body, "body")
	}
	return Note{
		QN:      stringField(body, "qn"),
		At:      stringField(body, "at"),
		Text:    text,
		Title:   stringField(body, "title"),
		Expires: stringField(body, "expires"),
		Attrs:   attrMap(body["attrs"]),
	}
}

// noteFromFullNode is the prompt read. Text comes from the node body.
// A search preview is not text, even when it is the only prose on the node.
func noteFromFullNode(body map[string]any) Note {
	text := stringField(body, "text")
	if text == "" {
		text = stringField(body, "body")
	}
	if text == "" {
		text = stringField(body, "content")
	}
	return Note{
		QN:      stringField(body, "qn"),
		At:      stringField(body, "at"),
		Text:    text,
		Title:   stringField(body, "title"),
		Expires: stringField(body, "expires"),
		Attrs:   attrMap(body["attrs"]),
	}
}

func notesFrom(body map[string]any) []Note {
	raw, ok := body["notes"].([]any)
	if !ok {
		return nil
	}
	out := make([]Note, 0, len(raw))
	for _, item := range raw {
		note, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, Note{
			QN:      stringField(note, "qn"),
			At:      stringField(note, "at"),
			Text:    stringField(note, "text"),
			Title:   stringField(note, "title"),
			Expires: stringField(note, "expires"),
			Attrs:   attrMap(note["attrs"]),
		})
	}
	return out
}
