package catalog

import (
	"testing"
)

func known() *Graph {
	return New(Snapshot{
		Loaded: true,
		Source: "file",
		Map:    "catalog",
		Nodes: []Node{
			{Identity: QN("catalog", "web-0"), Name: "web-0", QN: QN("catalog", "web-0"), Team: "learn", Namespace: "alwayson-learn", Calls: []string{"payments"}},
			{Identity: QN("catalog", "payments"), Name: "payments", QN: QN("catalog", "payments"), Team: "learn", Namespace: "alwayson-learn"},
			{Identity: QN("catalog", "web"), Name: "web", QN: QN("catalog", "web"), Team: "learn"},
			{Identity: QN("catalog", "a"), Name: "a", QN: QN("catalog", "a"), Calls: []string{"b", "ghost"}},
			{Identity: QN("catalog", "b"), Name: "b", QN: QN("catalog", "b"), Calls: []string{"c"}},
			{Identity: QN("catalog", "c"), Name: "c", QN: QN("catalog", "c"), Calls: []string{"a"}},
			{Identity: QN("catalog", "twin-a"), Name: "twin", QN: QN("catalog", "twin-a"), Namespace: "one"},
			{Identity: QN("catalog", "twin-b"), Name: "twin", QN: QN("catalog", "twin-b"), Namespace: "two"},
		},
	})
}

func TestKnownGraphEdgesAndCounts(t *testing.T) {
	g := known()
	web := g.Lookup("web-0", "")
	if web.Kind != "found" || web.Node.QN != QN("catalog", "web-0") {
		t.Fatalf("lookup = %+v", web)
	}
	direct := g.Direct(web.Node.Identity)
	if len(direct.Downstream) != 1 || direct.Downstream[0] != "payments" || direct.DownstreamCount != 1 {
		t.Fatalf("web-0 downstream = %+v", direct)
	}
	pay := g.Direct(QN("catalog", "payments"))
	if pay.Dependents != 1 || pay.UpstreamCount != 1 || pay.Upstream[0] != "web-0" {
		t.Fatalf("payments dependents = %+v", pay)
	}
	byQN := g.Lookup("", QN("catalog", "payments"))
	if byQN.Kind != "found" || byQN.Node.Name != "payments" {
		t.Fatalf("qn lookup = %+v", byQN)
	}
}

func TestWalkDirectionDepthCycleMissingAndTruncation(t *testing.T) {
	g := known()
	down, err := g.Walk("web-0", "", "down", 1)
	if err != nil {
		t.Fatal(err)
	}
	if down.Direction != DirDown || len(down.Downstream) != 1 || down.Downstream[0].Name != "payments" || down.Downstream[0].Provenance != "calls" || len(down.Upstream) != 0 {
		t.Fatalf("down = %+v", down)
	}
	if down.Source != "file" || down.Map != "catalog" {
		t.Fatalf("provenance = %+v", down)
	}
	up, err := g.Walk("", QN("catalog", "payments"), "up", 1)
	if err != nil || len(up.Upstream) != 1 || up.Upstream[0].Name != "web-0" || up.Upstream[0].Provenance != "inverse-calls" {
		t.Fatalf("up = %+v err=%v", up, err)
	}
	both, err := g.Walk("a", "", "both", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHop(both.Downstream, "b", 1) || !hasHop(both.Downstream, "c", 2) || !hasHop(both.Downstream, "ghost", 1) {
		t.Fatalf("both = %+v", both.Downstream)
	}
	ghost := hopNamed(both.Downstream, "ghost")
	if ghost == nil || !ghost.Missing || ghost.Provenance != "calls" {
		t.Fatalf("missing = %+v", ghost)
	}
	if both.Missing < 1 {
		t.Fatalf("missing count = %+v", both)
	}
	cycle, err := g.Walk("a", "", "down", 3)
	if err != nil {
		t.Fatal(err)
	}
	var looped bool
	for _, hop := range cycle.Downstream {
		if hop.Cycle && hop.Name == "a" {
			looped = true
		}
	}
	if !looped || cycle.Cycles < 1 {
		t.Fatalf("cycle = %+v", cycle.Downstream)
	}
	short, err := g.Walk("a", "", "down", 1)
	if err != nil || !short.Truncated {
		t.Fatalf("depth 1 should truncate before c: %+v err=%v", short, err)
	}
	if _, err := g.Walk("a", "", "sideways", 1); err == nil {
		t.Fatal("bad direction")
	}
	if _, err := g.Walk("a", "", "down", 4); err == nil {
		t.Fatal("depth 4")
	}
	if _, err := g.Walk("", "", "down", 1); err == nil {
		t.Fatal("missing name")
	}
	clamped, err := g.Walk("web-0", "", "", 0)
	if err != nil || clamped.Direction != DirBoth || clamped.Depth != 1 {
		t.Fatalf("defaults = %+v err=%v", clamped, err)
	}
}

func TestAmbiguousAndMissingNames(t *testing.T) {
	g := known()
	miss := g.Lookup("absent", "")
	if miss.Kind != "missing" {
		t.Fatalf("missing = %+v", miss)
	}
	walk, err := g.Walk("absent", "", "down", 1)
	if err != nil || walk.Note != "no matching service" || len(walk.Downstream)+len(walk.Upstream) != 0 {
		t.Fatalf("missing walk = %+v err=%v", walk, err)
	}
	hit := g.Lookup("twin", "")
	if hit.Kind != "ambiguous" || len(hit.Matches) != 2 {
		t.Fatalf("ambiguous = %+v", hit)
	}
	rejected, err := g.Walk("twin", "", "both", 2)
	if err != nil || rejected.Note != "ambiguous service name" || len(rejected.Matches) != 2 || len(rejected.Downstream) != 0 {
		t.Fatalf("rejected = %+v err=%v", rejected, err)
	}
	one, err := g.Walk("", QN("catalog", "twin-a"), "down", 1)
	if err != nil || one.Service != "twin" || one.Note == "ambiguous service name" {
		t.Fatalf("exact qn should select one twin: %+v err=%v", one, err)
	}
	if _, err := g.Walk("web-0", QN("catalog", "payments"), "down", 1); err == nil {
		t.Fatal("name and qn disagree")
	}
}

func TestParseLearningCatalog(t *testing.T) {
	nodes, err := LoadFile("../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	g := New(Snapshot{Loaded: true, Source: "file", Map: "catalog", Nodes: nodes})
	if len(g.Nodes()) != 3 {
		t.Fatalf("nodes = %d", len(g.Nodes()))
	}
	walk, err := g.Walk("web-0", "", "down", 1)
	if err != nil || len(walk.Downstream) != 1 || walk.Downstream[0].Name != "payments" {
		t.Fatalf("catalog walk = %+v err=%v", walk, err)
	}
	if walk.Downstream[0].QN != QN("catalog", "payments") {
		t.Fatalf("stable qn = %s", walk.Downstream[0].QN)
	}
}

func hasHop(hops []Hop, name string, distance int) bool {
	hop := hopNamed(hops, name)
	return hop != nil && hop.Distance == distance
}

func hopNamed(hops []Hop, name string) *Hop {
	for i := range hops {
		if hops[i].Name == name || (hops[i].Missing && hops[i].Raw == name) {
			return &hops[i]
		}
	}
	return nil
}
