// Package catalog is the service graph behind get_services and get_dependencies.
//
// Identity is the node QN when the catalog has one. A name is a label and is
// rejected when more than one node uses it. Downstream edges are calls: the
// services this one depends on. Upstream edges are called_by: the services
// that depend on this one. direction down walks calls and direction up walks
// called_by, so the walk matches those fields.
package catalog

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	DirUp   = "up"
	DirDown = "down"
	DirBoth = "both"

	maxHops = 64
)

// Node is one catalog service. Identity is stable across a snapshot.
// Calls are the services this one depends on. CalledBy are its callers.
type Node struct {
	Identity   string
	Name       string
	QN         string
	Namespace  string
	Team       string
	Domain     string
	Cluster    string
	Tier       int
	TierKnown  bool
	Blast      float64
	BlastKnown bool
	Calls      []string
	CalledBy   []string
	Resolved   time.Time
}

// Snapshot is one immutable catalog load.
type Snapshot struct {
	Loaded   bool
	Source   string
	Map      string
	LoadedAt time.Time
	Stale    bool
	Note     string
	Nodes    []Node
}

// Direct is the resolved neighbourhood of one node.
type Direct struct {
	Upstream        []string
	Downstream      []string
	UpstreamCount   int
	DownstreamCount int
	Dependents      int
	MissingEdges    int
}

// Hop is one step of a dependency walk.
type Hop struct {
	Name       string
	QN         string
	Identity   string
	Distance   int
	Via        string
	Provenance string
	Raw        string
	Missing    bool
	Ambiguous  bool
	Cycle      bool
}

// Walk is the result of get_dependencies.
type Walk struct {
	Service    string
	QN         string
	Identity   string
	Direction  string
	Depth      int
	Upstream   []Hop
	Downstream []Hop
	Truncated  bool
	Cycles     int
	Missing    int
	Source     string
	Map        string
	Stale      bool
	Note       string
	Matches    []string
}

// Hit is one exact lookup.
type Hit struct {
	Node    Node
	Kind    string
	Matches []string
}

type link struct {
	ID         string
	Name       string
	QN         string
	Raw        string
	Provenance string
	Missing    bool
	Ambiguous  bool
}

type nodeState struct {
	Node
	Up   []link
	Down []link
	seen map[string]bool
}

// Graph is a snapshot with resolved edges.
type Graph struct {
	snap   Snapshot
	byID   map[string]*nodeState
	byName map[string][]string
	byQN   map[string]string
	order  []string
}

// New resolves edges for a snapshot. A duplicate identity is dropped.
func New(snap Snapshot) *Graph {
	g := &Graph{
		snap:   snap,
		byID:   map[string]*nodeState{},
		byName: map[string][]string{},
		byQN:   map[string]string{},
	}
	for _, n := range snap.Nodes {
		n.Name = strings.TrimSpace(n.Name)
		n.QN = strings.TrimSpace(n.QN)
		n.Identity = strings.TrimSpace(n.Identity)
		if n.Identity == "" {
			n.Identity = n.QN
		}
		if n.Identity == "" {
			n.Identity = n.Name
		}
		if n.Identity == "" || n.Name == "" {
			continue
		}
		if _, ok := g.byID[n.Identity]; ok {
			continue
		}
		n.Calls = append([]string(nil), n.Calls...)
		n.CalledBy = append([]string(nil), n.CalledBy...)
		g.byID[n.Identity] = &nodeState{Node: n, seen: map[string]bool{}}
		g.order = append(g.order, n.Identity)
		g.byName[n.Name] = append(g.byName[n.Name], n.Identity)
		if n.QN != "" {
			if _, ok := g.byQN[n.QN]; !ok {
				g.byQN[n.QN] = n.Identity
			}
		}
	}
	for name, ids := range g.byName {
		sort.Strings(ids)
		g.byName[name] = ids
	}
	for _, id := range g.order {
		st := g.byID[id]
		for _, raw := range st.Calls {
			g.add(st, raw, DirDown, "calls")
		}
		for _, raw := range st.CalledBy {
			g.add(st, raw, DirUp, "called_by")
		}
	}
	g.addInverse()
	return g
}

func (g *Graph) add(from *nodeState, raw, dir, provenance string) {
	raw = strings.TrimSpace(raw)
	if from == nil || raw == "" {
		return
	}
	lk := link{Raw: raw, Provenance: provenance}
	id, kind := g.resolveRaw(raw)
	switch kind {
	case "found":
		lk.ID = id
		lk.Name = g.byID[id].Name
		lk.QN = g.byID[id].QN
	case "ambiguous":
		lk.Ambiguous = true
	default:
		lk.Missing = true
	}
	key := dir + "\x00" + raw + "\x00" + lk.ID
	if from.seen[key] {
		return
	}
	from.seen[key] = true
	if dir == DirDown {
		from.Down = append(from.Down, lk)
		return
	}
	from.Up = append(from.Up, lk)
}

func (g *Graph) addInverse() {
	type extra struct {
		to *nodeState
		lk link
		up bool
	}
	var extras []extra
	for _, id := range g.order {
		from := g.byID[id]
		for _, lk := range from.Down {
			if lk.ID == "" {
				continue
			}
			to := g.byID[lk.ID]
			if to == nil || to.has(DirUp, id) {
				continue
			}
			extras = append(extras, extra{to: to, up: true, lk: link{
				ID: id, Name: from.Name, QN: from.QN, Provenance: "inverse-calls",
			}})
		}
		for _, lk := range from.Up {
			if lk.ID == "" {
				continue
			}
			to := g.byID[lk.ID]
			if to == nil || to.has(DirDown, id) {
				continue
			}
			extras = append(extras, extra{to: to, lk: link{
				ID: id, Name: from.Name, QN: from.QN, Provenance: "inverse-called_by",
			}})
		}
	}
	for _, ex := range extras {
		if ex.up {
			ex.to.Up = append(ex.to.Up, ex.lk)
			continue
		}
		ex.to.Down = append(ex.to.Down, ex.lk)
	}
}

func (st *nodeState) has(dir, id string) bool {
	links := st.Down
	if dir == DirUp {
		links = st.Up
	}
	for _, lk := range links {
		if lk.ID == id {
			return true
		}
	}
	return false
}

func (g *Graph) resolveRaw(raw string) (string, string) {
	if _, ok := g.byID[raw]; ok {
		return raw, "found"
	}
	if id, ok := g.byQN[raw]; ok {
		return id, "found"
	}
	ids := g.byName[raw]
	switch len(ids) {
	case 0:
		return "", "missing"
	case 1:
		return ids[0], "found"
	default:
		return "", "ambiguous"
	}
}

// Source reports where the snapshot was loaded from.
func (g *Graph) Source() string {
	if g == nil {
		return ""
	}
	return g.snap.Source
}

// Map reports the catalog map label.
func (g *Graph) Map() string {
	if g == nil {
		return ""
	}
	return g.snap.Map
}

// Stale reports a failed refresh that kept an older snapshot.
func (g *Graph) Stale() bool {
	return g != nil && g.snap.Stale
}

// LoadedAt is the snapshot clock.
func (g *Graph) LoadedAt() time.Time {
	if g == nil {
		return time.Time{}
	}
	return g.snap.LoadedAt
}

// Note is the snapshot note, such as a failed refresh.
func (g *Graph) Note() string {
	if g == nil {
		return ""
	}
	return g.snap.Note
}

// Nodes returns the services in insertion order.
func (g *Graph) Nodes() []Node {
	if g == nil {
		return nil
	}
	out := make([]Node, 0, len(g.order))
	for _, id := range g.order {
		out = append(out, g.byID[id].Node)
	}
	return out
}

// Direct returns the resolved names one hop away.
func (g *Graph) Direct(identity string) Direct {
	var d Direct
	if g == nil {
		return d
	}
	st := g.byID[identity]
	if st == nil {
		return d
	}
	d.Upstream = namesOf(st.Up, &d.MissingEdges)
	d.Downstream = namesOf(st.Down, &d.MissingEdges)
	d.UpstreamCount = len(d.Upstream)
	d.DownstreamCount = len(d.Downstream)
	d.Dependents = d.UpstreamCount
	return d
}

func namesOf(links []link, missing *int) []string {
	var out []string
	seen := map[string]bool{}
	for _, lk := range links {
		if lk.Missing || lk.Ambiguous || lk.ID == "" {
			*missing++
			continue
		}
		if lk.Name == "" || seen[lk.Name] {
			continue
		}
		seen[lk.Name] = true
		out = append(out, lk.Name)
	}
	sort.Strings(out)
	return out
}

// Lookup resolves one service. A name that matches two nodes is ambiguous.
func (g *Graph) Lookup(name, qn string) Hit {
	name = strings.TrimSpace(name)
	qn = strings.TrimSpace(qn)
	if g == nil || (name == "" && qn == "") {
		return Hit{Kind: "invalid"}
	}
	if qn != "" {
		id, ok := g.byQN[qn]
		if !ok {
			return Hit{Kind: "missing"}
		}
		st := g.byID[id]
		if name != "" && st.Name != name {
			return Hit{Kind: "mismatch"}
		}
		return Hit{Kind: "found", Node: st.Node}
	}
	ids := g.byName[name]
	switch len(ids) {
	case 0:
		return Hit{Kind: "missing"}
	case 1:
		return Hit{Kind: "found", Node: g.byID[ids[0]].Node}
	default:
		matches := make([]string, 0, len(ids))
		for _, id := range ids {
			st := g.byID[id]
			if st.QN != "" {
				matches = append(matches, st.QN)
				continue
			}
			matches = append(matches, st.Identity)
		}
		return Hit{Kind: "ambiguous", Matches: matches}
	}
}

// Walk follows up, down, or both for depth 1 through 3.
// Depth 0 means 1. A cycle is reported and is not expanded.
// A named edge with no node is missing. Edges past the depth set truncated.
func (g *Graph) Walk(name, qn, direction string, depth int) (Walk, error) {
	dir, err := ParseDirection(direction)
	if err != nil {
		return Walk{}, err
	}
	if depth == 0 {
		depth = 1
	}
	if depth < 1 || depth > 3 {
		return Walk{}, fmt.Errorf("depth must be from 1 to 3")
	}
	name = strings.TrimSpace(name)
	qn = strings.TrimSpace(qn)
	if name == "" && qn == "" {
		return Walk{}, fmt.Errorf("name or qn is required")
	}
	w := Walk{
		Service: name, QN: qn, Direction: dir, Depth: depth,
		Upstream: []Hop{}, Downstream: []Hop{},
	}
	if g != nil {
		w.Source = g.snap.Source
		w.Map = g.snap.Map
		w.Stale = g.snap.Stale
	}
	hit := g.Lookup(name, qn)
	switch hit.Kind {
	case "ambiguous":
		w.Note = "ambiguous service name"
		w.Matches = hit.Matches
		return w, nil
	case "missing", "invalid":
		w.Note = "no matching service"
		return w, nil
	case "mismatch":
		return Walk{}, fmt.Errorf("name does not match qn")
	}
	w.Service = hit.Node.Name
	w.QN = hit.Node.QN
	w.Identity = hit.Node.Identity
	if dir == DirUp || dir == DirBoth {
		hops, truncated, cycles, missing := g.bfs(hit.Node.Identity, DirUp, depth)
		w.Upstream = hops
		w.Truncated = w.Truncated || truncated
		w.Cycles += cycles
		w.Missing += missing
	}
	if dir == DirDown || dir == DirBoth {
		hops, truncated, cycles, missing := g.bfs(hit.Node.Identity, DirDown, depth)
		w.Downstream = hops
		w.Truncated = w.Truncated || truncated
		w.Cycles += cycles
		w.Missing += missing
	}
	if g != nil && g.snap.Note != "" {
		w.Note = joinNote(w.Note, g.snap.Note)
	}
	return w, nil
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" || a == b {
		return a
	}
	return a + "; " + b
}

type step struct {
	lk   link
	dist int
	via  string
}

func (g *Graph) bfs(start, dir string, depth int) ([]Hop, bool, int, int) {
	var hops []Hop
	var truncated bool
	var cycles, missing int
	if g == nil || g.byID[start] == nil {
		return []Hop{}, false, 0, 0
	}
	seen := map[string]bool{start: true}
	q := g.expand(start, 0, g.byID[start].Name, dir)
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		hop := Hop{
			Name: cur.lk.Name, QN: cur.lk.QN, Identity: cur.lk.ID,
			Distance: cur.dist, Via: cur.via, Provenance: cur.lk.Provenance, Raw: cur.lk.Raw,
			Missing: cur.lk.Missing, Ambiguous: cur.lk.Ambiguous,
		}
		if cur.lk.Missing || cur.lk.Ambiguous || cur.lk.ID == "" {
			if !hop.Ambiguous {
				hop.Missing = true
			}
			missing++
			hops = append(hops, hop)
			if len(hops) >= maxHops {
				truncated = true
				break
			}
			continue
		}
		if seen[cur.lk.ID] {
			hop.Cycle = true
			cycles++
			hops = append(hops, hop)
			if len(hops) >= maxHops {
				truncated = true
				break
			}
			continue
		}
		seen[cur.lk.ID] = true
		hops = append(hops, hop)
		if len(hops) >= maxHops {
			truncated = true
			break
		}
		next := g.byID[cur.lk.ID]
		links := next.Down
		if dir == DirUp {
			links = next.Up
		}
		if cur.dist >= depth {
			if len(links) > 0 {
				truncated = true
			}
			continue
		}
		q = append(q, g.expand(cur.lk.ID, cur.dist, next.Name, dir)...)
	}
	sort.SliceStable(hops, func(i, j int) bool {
		if hops[i].Distance != hops[j].Distance {
			return hops[i].Distance < hops[j].Distance
		}
		if hops[i].Name != hops[j].Name {
			return hops[i].Name < hops[j].Name
		}
		if hops[i].QN != hops[j].QN {
			return hops[i].QN < hops[j].QN
		}
		return hops[i].Raw < hops[j].Raw
	})
	return hops, truncated, cycles, missing
}

func (g *Graph) expand(id string, parentDist int, via, dir string) []step {
	st := g.byID[id]
	if st == nil || parentDist >= 3 {
		return nil
	}
	links := st.Down
	if dir == DirUp {
		links = st.Up
	}
	out := make([]step, 0, len(links))
	for _, lk := range links {
		out = append(out, step{lk: lk, dist: parentDist + 1, via: via})
	}
	return out
}

// ParseDirection accepts up, down, both, and the field names upstream and downstream.
func ParseDirection(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", DirBoth:
		return DirBoth, nil
	case DirUp, "upstream":
		return DirUp, nil
	case DirDown, "downstream":
		return DirDown, nil
	default:
		return "", fmt.Errorf("direction must be up, down, or both")
	}
}
