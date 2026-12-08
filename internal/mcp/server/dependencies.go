package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/observe"
)

const (
	descServices = "List catalog services, or one service by exact name or qn. upstream are callers (called_by). downstream are calls, the services this one depends on. dependents is the direct caller count. An ambiguous name is rejected. Read-only."
	descDeps     = "Walk service edges. direction up follows upstream callers, down follows downstream calls, both walks both. depth is 1, 2, or 3. Cycles, missing edges, truncation, and source are reported. Read-only."
)

// readOnlyTools are the handlers chat, voice, reflection, and /api may call.
var readOnlyTools = map[string]bool{
	"get_version":      true,
	"get_issues":       true,
	"get_events":       true,
	"get_services":     true,
	"get_health":       true,
	"get_dependencies": true,
	"get_usage":        true,
	"get_rules":        true,
	"get_predictions":  true,
}

type depArgs struct {
	Name      string `json:"name,omitempty" jsonschema:"exact service name; provide name or qn"`
	QN        string `json:"qn,omitempty" jsonschema:"exact catalog qn; provide name or qn"`
	Direction string `json:"direction,omitempty" jsonschema:"up, down, or both. up follows callers. down follows calls. Default both"`
	Depth     int    `json:"depth,omitempty" jsonschema:"hops to walk, 1 through 3. Default 1"`
}

type depOut struct {
	Service    string   `json:"service,omitempty"`
	QN         string   `json:"qn,omitempty"`
	Identity   string   `json:"identity,omitempty"`
	Direction  string   `json:"direction,omitempty"`
	Depth      int      `json:"depth,omitempty"`
	Upstream   []hopOut `json:"upstream"`
	Downstream []hopOut `json:"downstream"`
	Truncated  bool     `json:"truncated,omitempty"`
	Cycles     int      `json:"cycles,omitempty"`
	Missing    int      `json:"missing,omitempty"`
	Source     string   `json:"source,omitempty"`
	Map        string   `json:"map,omitempty"`
	Stale      bool     `json:"stale,omitempty"`
	Note       string   `json:"note,omitempty"`
	Matches    []string `json:"matches,omitempty"`
}

type hopOut struct {
	Name       string `json:"name,omitempty"`
	QN         string `json:"qn,omitempty"`
	Identity   string `json:"identity,omitempty"`
	Distance   int    `json:"distance"`
	Via        string `json:"via,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Raw        string `json:"raw,omitempty"`
	Missing    bool   `json:"missing,omitempty"`
	Ambiguous  bool   `json:"ambiguous,omitempty"`
	Cycle      bool   `json:"cycle,omitempty"`
}

func (s *Server) getDependencies(_ context.Context, _ *mcp.CallToolRequest, in depArgs) (*mcp.CallToolResult, depOut, error) {
	empty := depOut{Upstream: []hopOut{}, Downstream: []hopOut{}}
	g, ok := s.readGraph()
	if !ok {
		empty.Note = "service catalog is not configured"
		return nil, empty, nil
	}
	walk, err := g.Walk(in.Name, in.QN, in.Direction, in.Depth)
	if err != nil {
		return nil, empty, err
	}
	return nil, walkOut(walk), nil
}

func walkOut(walk catalog.Walk) depOut {
	out := depOut{
		Service: walk.Service, QN: walk.QN, Identity: walk.Identity,
		Direction: walk.Direction, Depth: walk.Depth,
		Upstream: hopsOut(walk.Upstream), Downstream: hopsOut(walk.Downstream),
		Truncated: walk.Truncated, Cycles: walk.Cycles, Missing: walk.Missing,
		Source: walk.Source, Map: walk.Map, Stale: walk.Stale,
		Note: walk.Note, Matches: walk.Matches,
	}
	if out.Upstream == nil {
		out.Upstream = []hopOut{}
	}
	if out.Downstream == nil {
		out.Downstream = []hopOut{}
	}
	return out
}

func hopsOut(hops []catalog.Hop) []hopOut {
	out := make([]hopOut, 0, len(hops))
	for _, hop := range hops {
		out = append(out, hopOut{
			Name: hop.Name, QN: hop.QN, Identity: hop.Identity, Distance: hop.Distance,
			Via: hop.Via, Provenance: hop.Provenance, Raw: hop.Raw,
			Missing: hop.Missing, Ambiguous: hop.Ambiguous, Cycle: hop.Cycle,
		})
	}
	return out
}

func (s *Server) readGraph() (*catalog.Graph, bool) {
	if s != nil && s.src.Catalog != nil {
		snap := s.src.Catalog.Snapshot()
		if snap.Loaded {
			return catalog.New(snap), true
		}
	}
	if s == nil || s.src.Services == nil {
		return nil, false
	}
	return catalog.New(catalog.Snapshot{
		Loaded: true,
		Source: "process",
		Nodes:  nodesFromRecords(s.src.Services.List()),
	}), true
}

func nodesFromRecords(recs []observe.ServiceRecord) []catalog.Node {
	out := make([]catalog.Node, 0, len(recs))
	for _, rec := range recs {
		identity := rec.QN
		if identity == "" {
			identity = rec.Cluster + "/" + rec.Name
		}
		out = append(out, catalog.Node{
			Identity: identity, Name: rec.Name, QN: rec.QN, Team: rec.Team, Cluster: rec.Cluster,
			Tier: rec.Tier, TierKnown: rec.TierKnown, Blast: rec.Blast, BlastKnown: rec.BlastKnown,
			Calls: append([]string(nil), rec.Downstream...), CalledBy: append([]string(nil), rec.Upstream...),
			Resolved: rec.Resolved,
		})
	}
	return out
}

func (s *Server) oneService(g *catalog.Graph, name, qn string, q query) (*mcp.CallToolResult, serviceOut, error) {
	empty := serviceOut{Services: []map[string]any{}, Source: g.Source(), Stale: g.Stale()}
	hit := g.Lookup(name, qn)
	switch hit.Kind {
	case "ambiguous":
		empty.Note = "ambiguous service name"
		empty.Matches = hit.Matches
		return nil, empty, nil
	case "mismatch":
		return nil, empty, fmt.Errorf("name does not match qn")
	case "missing", "invalid":
		empty.Note = "no matching service"
		return nil, empty, nil
	}
	item, _ := s.serviceView(g, hit.Node)
	items, err := projectAll([]serviceItem{item}, q.fields, serviceFields)
	if err != nil {
		return nil, empty, err
	}
	return nil, serviceOut{Services: items, Total: 1, Source: g.Source(), Stale: g.Stale()}, nil
}

func (s *Server) serviceView(g *catalog.Graph, node catalog.Node) (serviceItem, observe.ServiceRecord) {
	direct := g.Direct(node.Identity)
	item := serviceItem{
		Name: node.Name, QN: node.QN, Namespace: node.Namespace, Domain: node.Domain, Team: node.Team,
		Downstream: append([]string{}, direct.Downstream...), Upstream: append([]string{}, direct.Upstream...),
		DownstreamCount: direct.DownstreamCount, UpstreamCount: direct.UpstreamCount, Dependents: direct.Dependents,
		MissingEdges: direct.MissingEdges, OpenIssueCount: s.openFor(node.Name, node.Cluster),
		Cluster: node.Cluster, Source: g.Source(), LastResolved: rfc3339(node.Resolved),
	}
	if item.Downstream == nil {
		item.Downstream = []string{}
	}
	if item.Upstream == nil {
		item.Upstream = []string{}
	}
	if node.TierKnown {
		tier := node.Tier
		item.Tier = &tier
	}
	if node.BlastKnown {
		blast := node.Blast
		item.BlastRadius = &blast
	}
	rec := observe.ServiceRecord{
		Cluster: node.Cluster, Name: node.Name, QN: node.QN, Team: node.Team,
		Tier: node.Tier, TierKnown: node.TierKnown, Blast: node.Blast, BlastKnown: node.BlastKnown,
		Downstream: item.Downstream, Upstream: item.Upstream, Resolved: node.Resolved,
	}
	return item, rec
}

func (s *Server) openFor(name, cluster string) int {
	counts := openCounts(s.src.Issues)
	if cluster != "" {
		return counts[cluster+"\x00"+name]
	}
	n := 0
	suffix := "\x00" + name
	for key, count := range counts {
		if strings.HasSuffix(key, suffix) {
			n += count
		}
	}
	return n
}

// Call runs one read-only tool. Chat, voice, and /api use this allowlist.
// Write tools are not registered and are rejected here as well.
func (s *Server) Call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if !readOnlyTools[name] {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	switch name {
	case "get_version":
		_, out, err := s.getVersion(ctx, nil, struct{}{})
		return mustMap(out), err
	case "get_issues":
		var in issueArgs
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		_, out, err := s.getIssues(ctx, nil, in)
		return mustMap(out), err
	case "get_events":
		var in eventArgs
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		_, out, err := s.getEvents(ctx, nil, in)
		return mustMap(out), err
	case "get_services":
		var in serviceArgs
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		_, out, err := s.getServices(ctx, nil, in)
		return mustMap(out), err
	case "get_health":
		_, out, err := s.getHealth(ctx, nil, healthArgs{})
		return mustMap(out), err
	case "get_dependencies":
		var in depArgs
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		_, out, err := s.getDependencies(ctx, nil, in)
		return mustMap(out), err
	case "get_usage":
		_, out, err := s.getUsage(ctx, nil, struct{}{})
		return mustMap(out), err
	case "get_rules":
		_, out, err := s.getRules(ctx, nil, struct{}{})
		return mustMap(out), err
	case "get_predictions":
		_, out, err := s.getPredictions(ctx, nil, struct{}{})
		return mustMap(out), err
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func mustMap(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return map[string]any{"error": "result encoding failed"}
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return map[string]any{"error": "result encoding failed"}
	}
	return out
}
