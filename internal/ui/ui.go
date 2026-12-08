// Package ui serves the loopback UI on the same listener as /mcp.
//
// Pages are embedded ES modules. /api reuses the read-only MCP handlers.
// Cluster values are written with textContent in the browser. The Gemini key
// is not part of any response.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/chat"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

//go:embed static
var staticFS embed.FS

// ToolCaller is the read-only MCP allowlist.
type ToolCaller interface {
	Call(ctx context.Context, name string, args map[string]any) (map[string]any, error)
}

// IssueLister supplies open issues for the graph.
type IssueLister interface {
	List() []issue.Issue
}

// EventLister supplies the process event buffer.
type EventLister interface {
	List() []observe.EventRecord
}

// Options configure the UI. A nil Chat or Live disables that endpoint.
type Options struct {
	Tools       ToolCaller
	Catalog     *catalog.Store
	Issues      IssueLister
	Events      EventLister
	Refresh     func(context.Context) error
	CatalogTTL  time.Duration
	Chat        *chat.Engine
	ChatModel   string
	ChatTimeout time.Duration
	Live        LiveDialer
	VoiceModel  string
	Usage       *usage.Tracker
	Workspace   string
	Version     string
	Log         zerolog.Logger
	Now         func() time.Time
}

// Register mounts the UI and /api on mux. The caller wraps the mux with the
// loopback Host and Origin checks.
func Register(mux *http.ServeMux, o Options) {
	if mux == nil {
		return
	}
	if o.CatalogTTL <= 0 {
		o.CatalogTTL = 5 * time.Minute
	}
	if o.ChatTimeout <= 0 {
		o.ChatTimeout = 2 * time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Log = o.Log.With().Str("component", "ui").Logger()
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	file := func(name string) http.Handler {
		return secure(noCache(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, sub, name)
		})))
	}
	mux.HandleFunc("GET /api/config", o.config)
	mux.HandleFunc("GET /api/issues", o.tool("get_issues"))
	mux.HandleFunc("GET /api/events", o.tool("get_events"))
	mux.HandleFunc("GET /api/services", o.tool("get_services"))
	mux.HandleFunc("GET /api/health", o.tool("get_health"))
	mux.HandleFunc("GET /api/usage", o.tool("get_usage"))
	mux.HandleFunc("GET /api/rules", o.tool("get_rules"))
	mux.HandleFunc("GET /api/predictions", o.tool("get_predictions"))
	mux.HandleFunc("GET /api/dependencies", o.tool("get_dependencies"))
	mux.HandleFunc("GET /api/graph", o.graph)
	mux.HandleFunc("POST /api/chat", o.chat)
	mux.HandleFunc("GET /api/voice", o.voice)
	mux.Handle("GET /{$}", file("index.html"))
	for _, name := range []string{
		"app.js", "api.js", "dom.js", "graph.js", "events.js", "issues.js", "health.js", "usage.js",
		"detail.js", "chat.js", "voice.js", "markdown.js", "pcm-worklet.js", "style.css", "favicon.svg",
	} {
		mux.Handle("GET /"+name, file(name))
	}
}

func secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (o Options) config(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"chat":        o.Chat != nil,
		"voice":       o.Live != nil && o.Chat != nil,
		"chat_model":  o.ChatModel,
		"voice_model": o.VoiceModel,
		"workspace":   o.Workspace,
		"version":     o.Version,
	})
}

func (o Options) tool(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if o.Tools == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "tools are not configured"})
			return
		}
		args, err := queryArgs(r.URL.Query())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		out, err := o.Tools.Call(r.Context(), name, args)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func queryArgs(q map[string][]string) (map[string]any, error) {
	args := map[string]any{}
	for key, vals := range q {
		if len(vals) == 0 {
			continue
		}
		switch key {
		case "limit", "offset", "depth", "min_tier", "max_tier":
			n, err := strconv.Atoi(vals[0])
			if err != nil {
				return nil, fmt.Errorf("%s must be a number", key)
			}
			args[key] = n
		case "min_blast_radius", "max_blast_radius":
			n, err := strconv.ParseFloat(vals[0], 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be a number", key)
			}
			args[key] = n
		case "has_open_issues", "refresh":
			b, err := strconv.ParseBool(vals[0])
			if err != nil {
				return nil, fmt.Errorf("%s must be true or false", key)
			}
			args[key] = b
		case "service", "reason", "namespace", "severity", "outcome", "team", "fields":
			copied := make([]string, len(vals))
			copy(copied, vals)
			args[key] = copied
		default:
			if len(vals) > 1 {
				args[key] = vals
			} else {
				args[key] = vals[0]
			}
		}
	}
	return args, nil
}

type graphNode struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	QN         string   `json:"qn,omitempty"`
	Namespace  string   `json:"namespace,omitempty"`
	Team       string   `json:"team,omitempty"`
	Domain     string   `json:"domain,omitempty"`
	Tier       *int     `json:"tier,omitempty"`
	Blast      *float64 `json:"blast_radius,omitempty"`
	Severity   string   `json:"severity,omitempty"`
	Kind       string   `json:"kind"`
	OpenIssues int      `json:"open_issues"`
	EventCount int      `json:"event_count"`
	Upstream   []string `json:"upstream"`
	Downstream []string `json:"downstream"`
}

type graphEdge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	Provenance string `json:"provenance,omitempty"`
}

func (o Options) graph(w http.ResponseWriter, r *http.Request) {
	o.refreshCatalog(r)
	snap := catalog.Snapshot{}
	if o.Catalog != nil {
		snap = o.Catalog.Snapshot()
	}
	if !snap.Loaded {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes": []graphNode{}, "edges": []graphEdge{},
			"stale": false, "note": "catalog is missing",
			"event_count": o.eventCount(), "issue_count": o.issueCount(),
		})
		return
	}
	g := catalog.New(snap)
	issues := map[string]string{}
	openN := map[string]int{}
	if o.Issues != nil {
		for _, iss := range o.Issues.List() {
			if iss.Status == "closed" {
				continue
			}
			name := iss.Key.Service
			openN[name]++
			if rank(string(iss.Severity)) > rank(issues[name]) {
				issues[name] = string(iss.Severity)
			}
		}
	}
	events := map[string]int{}
	if o.Events != nil {
		for _, ev := range o.Events.List() {
			if ev.Service != "" {
				events[ev.Service]++
			}
		}
	}
	nodes := make([]graphNode, 0, len(g.Nodes()))
	index := map[string]string{}
	for _, node := range g.Nodes() {
		direct := g.Direct(node.Identity)
		item := graphNode{
			ID: node.Identity, Name: node.Name, QN: node.QN, Namespace: node.Namespace,
			Team: node.Team, Domain: node.Domain, Severity: issues[node.Name],
			OpenIssues: openN[node.Name], EventCount: events[node.Name],
			Upstream: direct.Upstream, Downstream: direct.Downstream,
		}
		if item.Upstream == nil {
			item.Upstream = []string{}
		}
		if item.Downstream == nil {
			item.Downstream = []string{}
		}
		if node.TierKnown {
			tier := node.Tier
			item.Tier = &tier
		}
		if node.BlastKnown {
			blast := node.Blast
			item.Blast = &blast
		}
		item.Kind = dotKind(item.Severity, item.EventCount)
		if item.Severity == "" {
			item.Severity = item.Kind
		}
		index[node.Name] = node.Identity
		index[node.QN] = node.Identity
		index[node.Identity] = node.Identity
		nodes = append(nodes, item)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	var edges []graphEdge
	seen := map[string]bool{}
	for _, node := range g.Nodes() {
		direct := g.Direct(node.Identity)
		for _, name := range direct.Downstream {
			target := index[name]
			if target == "" || target == node.Identity {
				continue
			}
			key := node.Identity + "\x00" + target
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, graphEdge{Source: node.Identity, Target: target, Provenance: "calls"})
		}
	}
	if edges == nil {
		edges = []graphEdge{}
	}
	note := snap.Note
	if note == "" && len(nodes) == 0 {
		note = "catalog is empty"
	}
	loaded := ""
	if !snap.LoadedAt.IsZero() {
		loaded = snap.LoadedAt.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes": nodes, "edges": edges, "source": snap.Source, "map": snap.Map,
		"loaded_at": loaded, "stale": snap.Stale, "note": note,
		"event_count": o.eventCount(), "issue_count": o.issueCount(),
	})
}

func (o Options) refreshCatalog(r *http.Request) {
	if o.Refresh == nil || o.Catalog == nil {
		return
	}
	force := r.URL.Query().Get("refresh") == "true"
	snap := o.Catalog.Snapshot()
	due := !snap.Loaded || snap.LoadedAt.IsZero() || o.Now().Sub(snap.LoadedAt) >= o.CatalogTTL
	if !force && !due {
		return
	}
	if err := o.Refresh(r.Context()); err != nil {
		o.Catalog.MarkStale("catalog refresh failed")
		o.Log.Warn().Str("err", "catalog refresh failed").Msg("catalog refresh failed")
	}
}

func (o Options) eventCount() int {
	if o.Events == nil {
		return 0
	}
	return len(o.Events.List())
}

func (o Options) issueCount() int {
	if o.Issues == nil {
		return 0
	}
	n := 0
	for _, iss := range o.Issues.List() {
		if iss.Status != "closed" {
			n++
		}
	}
	return n
}

func rank(severity string) int {
	switch severity {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	default:
		return 0
	}
}

func dotKind(severity string, events int) string {
	switch severity {
	case "critical":
		return "critical"
	case "warning", "info":
		return "signal"
	default:
		if events > 0 {
			return "signal"
		}
		return "noise"
	}
}

func (o Options) chat(w http.ResponseWriter, r *http.Request) {
	if o.Chat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "chat is disabled"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var body struct {
		Messages []chat.Message `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid chat body"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "stream unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), o.ChatTimeout)
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_ = o.Chat.Run(ctx, body.Messages, func(ev chat.Event) error {
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, raw); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
}
