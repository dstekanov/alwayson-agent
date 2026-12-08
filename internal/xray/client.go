// Package xray is the typed client for one named x-ray MCP server.
//
// The tool names and argument keys come from triageagent-dev/x-ray
// commit 71259c04 (internal/codegraph/mcpserver). The learning client
// follows the alwayson reference at 62aaf8a for the registry boundary:
// this package calls the Prompt 03 Manager and does not dial.
//
// search_graph     query, map, limit, kind, attr
// get_graph_node   qn
// remember         text, title, attrs, ttl
// recall           query, limit
//
// remember and recall have no map argument. The server writes only to
// the map named in the remember tool description. This client reads
// that description and refuses to write when it is not --xray-memory-map.
//
// update_code_graph is refused. forget is refused except ForgetUsageNote,
// which deletes one verified usage note after reading it back. A duplicate
// Event UID is left in place; it is not replaced.
package xray

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

const (
	toolSearch    = "search_graph"
	toolGetNode   = "get_graph_node"
	toolRemember  = "remember"
	toolRecall    = "recall"
	toolForget    = "forget"
	toolUpdate    = "update_code_graph"
	catalogSuffix = ".catalog.json::"
)

// readAttempts is the budget for an idempotent read. remember is not in it.
var readBackoffs = []time.Duration{0, 200 * time.Millisecond, 800 * time.Millisecond}

// memoryMapPatterns read the map name from the remember tool description.
// The first sentence is the session notes tool. The second is the tenant
// shared-memory tool in x-ray v2.12.0. The configured map must still match.
var memoryMapPatterns = []*regexp.Regexp{
	regexp.MustCompile(`the "([^"]+)" map`),
	regexp.MustCompile(`memory map "([^"]+)"`),
}

// Caller is the Prompt 03 registry. *mcpclient.Manager implements it.
type Caller interface {
	CallTool(ctx context.Context, server, tool string, args map[string]any) (*mcp.CallToolResult, error)
	ListTools(ctx context.Context, server string) ([]mcpclient.ToolInfo, error)
	HasServer(name string) bool
}

// Client talks to one x-ray server through Caller.
type Client struct {
	caller     Caller
	server     string
	catalog    string
	memory     string
	log        zerolog.Logger
	backoffs   []time.Duration
	tools      map[string]string
	ownedMap   string
	discovered bool
	// mu keeps two callers from using the one MCP session at the same time.
	// The analyzer worker and a reflection pass share this client.
	mu sync.Mutex
}

// New builds a client. catalog is --xray-map. memory is --xray-memory-map.
func New(caller Caller, server, catalog, memory string, log zerolog.Logger) *Client {
	return &Client{
		caller:   caller,
		server:   strings.TrimSpace(server),
		catalog:  strings.TrimSpace(catalog),
		memory:   strings.TrimSpace(memory),
		log:      log.With().Str("component", "xray").Str("server", strings.TrimSpace(server)).Logger(),
		backoffs: readBackoffs,
	}
}

// CatalogQN is the node id servicemap writes for one entry name.
// Label catalog and name web-0 is catalog//catalog.catalog.json::web-0.
func CatalogQN(mapName, name string) string {
	mapName = strings.TrimSpace(mapName)
	name = strings.TrimSpace(name)
	return mapName + "//" + mapName + catalogSuffix + name
}

// Discover reads tools/list once. A refused dial is not cached, so a later
// event can succeed after the registry connects. A map mismatch is cached:
// the server's memory map does not change for the life of the process.
func (c *Client) Discover(ctx context.Context) error {
	if c == nil || c.caller == nil {
		return errors.New("x-ray client is not configured")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.discovered {
		return c.discoveryError()
	}
	if !c.caller.HasServer(c.server) {
		return fmt.Errorf("%w: %s", mcpclient.ErrNotConnected, c.server)
	}
	tools, err := c.caller.ListTools(ctx, c.server)
	if err != nil {
		return err
	}
	found := make(map[string]string, len(tools))
	for _, tool := range tools {
		found[tool.Name] = tool.Description
	}
	owned, err := ownedMemoryMap(found[toolRemember])
	if err != nil && found[toolRemember] != "" {
		return err
	}
	c.tools = found
	c.ownedMap = owned
	c.discovered = true
	c.log.Info().Str("memoryMap", owned).Strs("tools", toolNames(found)).Msg("x-ray tools discovered")
	return nil
}

// WriteAllowed reports whether a remember call is permitted.
// Discovery has to have succeeded. A missing tool or a memory map other
// than the configured session map refuses the write.
func (c *Client) WriteAllowed() error {
	if c == nil {
		return errors.New("x-ray tools are not discovered")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.discovered {
		return errors.New("x-ray tools are not discovered")
	}
	return c.discoveryError()
}

func (c *Client) discoveryError() error {
	if c.tools[toolRemember] == "" || c.tools[toolSearch] == "" || c.tools[toolGetNode] == "" || c.tools[toolRecall] == "" {
		return errors.New("x-ray server is missing search_graph, get_graph_node, remember, or recall")
	}
	if c.ownedMap == "" {
		return errors.New("x-ray remember description does not name its memory map")
	}
	if c.ownedMap != c.memory {
		return fmt.Errorf("x-ray server owns memory map %q, --xray-memory-map is %q", c.ownedMap, c.memory)
	}
	return nil
}

func ownedMemoryMap(description string) (string, error) {
	for _, pattern := range memoryMapPatterns {
		match := pattern.FindStringSubmatch(description)
		if len(match) == 2 && strings.TrimSpace(match[1]) != "" {
			return match[1], nil
		}
	}
	return "", errors.New("remember description has no memory map")
}

func toolNames(tools map[string]string) []string {
	out := make([]string, 0, len(tools))
	for name := range tools {
		out = append(out, name)
	}
	return out
}

// Service is one catalog node. Fields stay unknown when the node omits them.
type Service struct {
	Name       string
	QN         string
	Kind       string
	Namespace  string
	Domain     string
	Tier       int
	TierKnown  bool
	Team       string
	Blast      float64
	BlastKnown bool
	Calls      []string
	CalledBy   []string
}

// Lookup reads one catalog node by the involved object's exact name.
// A missing node is (nil, nil). Any other name, including a shared team
// token, is a missing node. The lookup does not rank a search.
func (c *Client) Lookup(ctx context.Context, involvedName string) (*Service, error) {
	involvedName = strings.TrimSpace(involvedName)
	if involvedName == "" || c.catalog == "" {
		return nil, nil
	}
	qn := CatalogQN(c.catalog, involvedName)
	body, err := c.callRead(ctx, toolGetNode, map[string]any{"qn": qn})
	if err != nil {
		if isNodeMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	svc, ok := serviceFromNode(body, involvedName)
	if !ok {
		return nil, nil
	}
	return svc, nil
}

// EvidenceExists reports whether the session map holds this observed fact.
// The match is exact on type=event, evidence, workspace, and cluster.
// Search order is not a match. A search or node error is returned, and the
// caller must not remember.
func (c *Client) EvidenceExists(ctx context.Context, workspace, cluster, uid string) (bool, error) {
	return c.exactMemory(ctx, uid, "evidence="+strings.TrimSpace(uid), map[string]string{
		"type":      "event",
		"evidence":  strings.TrimSpace(uid),
		"workspace": strings.TrimSpace(workspace),
		"cluster":   strings.TrimSpace(cluster),
	})
}

// IssueNoteExists reports whether this process already stored the derived note
// for one issue id and one evidence UID. A note from another process does not match.
func (c *Client) IssueNoteExists(ctx context.Context, process, issueID, workspace, cluster, uid string) (bool, error) {
	return c.exactMemory(ctx, uid, "issue_evidence="+strings.TrimSpace(uid), map[string]string{
		"type":           "issue",
		"issue_id":       strings.TrimSpace(issueID),
		"process":        strings.TrimSpace(process),
		"workspace":      strings.TrimSpace(workspace),
		"cluster":        strings.TrimSpace(cluster),
		"issue_evidence": strings.TrimSpace(uid),
	})
}

// exactMemory searches by one attribute, then accepts a hit only when every
// required attribute is equal. The query string is sent because the tool
// requires one; it is not used to choose a hit.
func (c *Client) exactMemory(ctx context.Context, query, attr string, want map[string]string) (bool, error) {
	if c == nil {
		return false, errors.New("x-ray client is not configured")
	}
	for _, value := range want {
		if strings.TrimSpace(value) == "" {
			return false, errors.New("exact memory match is missing an attribute")
		}
	}
	body, err := c.callRead(ctx, toolSearch, map[string]any{
		"query": query,
		"map":   c.memory,
		"kind":  "Memory",
		"attr":  attr,
		"limit": 20,
	})
	if err != nil {
		return false, err
	}
	for _, hit := range hitsFrom(body) {
		if !strings.HasPrefix(hit.QN, c.memory+"//") || !strings.EqualFold(hit.Kind, "Memory") {
			continue
		}
		node, nerr := c.callRead(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return false, nerr
		}
		if attrsMatch(node, want) {
			return true, nil
		}
	}
	return false, nil
}

func attrsMatch(node map[string]any, want map[string]string) bool {
	for key, value := range want {
		if attrString(node, key) != value {
			return false
		}
	}
	return true
}

// FormatAttrs encodes remember attributes. Empty values are omitted.
// A key or value that contains '=' or ',' is rejected so the server cannot
// split it into a different attribute.
func FormatAttrs(pairs [][2]string) (string, error) {
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if strings.TrimSpace(pair[1]) == "" {
			continue
		}
		if strings.ContainsAny(pair[0], "=,") || strings.ContainsAny(pair[1], "=,") {
			return "", errAttrChar
		}
		parts = append(parts, pair[0]+"="+pair[1])
	}
	if len(parts) == 0 {
		return "", errors.New("x-ray attributes are empty")
	}
	return strings.Join(parts, ","), nil
}

// Note is one remembered observation.
type Note struct {
	QN      string
	At      string
	Text    string
	Title   string
	Expires string
	Attrs   map[string]string
}

// Remembered is the server's reply to one remember call.
type Remembered struct {
	Map     string
	QN      string
	Expires string
}

// RememberOnce writes one note. It does not retry. The caller has already
// checked the server-owned map and the Event UID.
func (c *Client) RememberOnce(ctx context.Context, text, title, attrs string) (Remembered, error) {
	if err := c.Discover(ctx); err != nil {
		return Remembered{}, err
	}
	if err := c.WriteAllowed(); err != nil {
		return Remembered{}, err
	}
	args := map[string]any{"text": text}
	if title != "" {
		args["title"] = title
	}
	if attrs != "" {
		args["attrs"] = attrs
	}
	body, err := c.callOnce(ctx, toolRemember, args)
	if err != nil {
		return Remembered{}, err
	}
	got := Remembered{
		Map:     stringField(body, "map"),
		QN:      stringField(body, "qn"),
		Expires: stringField(body, "expires"),
	}
	if got.Map != c.memory {
		return got, fmt.Errorf("remember wrote map %q, want %q", got.Map, c.memory)
	}
	return got, nil
}

// promptLookupLimit is the search page used to prove a prompt key is absent.
// A full page does not prove absence.
const promptLookupLimit = 20

// FindPromptNotes reads notes for one exact memory_key. Each hit contributes
// only a qn. The note text is the get_graph_node body, one attempt, with no
// retry. incomplete is true when the search page is full. forget and
// update_code_graph are not called.
func (c *Client) FindPromptNotes(ctx context.Context, memoryKey string) ([]Note, bool, error) {
	if c == nil {
		return nil, false, errors.New("x-ray client is not configured")
	}
	memoryKey = strings.TrimSpace(memoryKey)
	if memoryKey == "" {
		return nil, false, errors.New("prompt memory key is empty")
	}
	if err := c.Discover(ctx); err != nil {
		return nil, false, err
	}
	body, err := c.callOnce(ctx, toolSearch, map[string]any{
		"query": memoryKey,
		"map":   c.memory,
		"kind":  "Memory",
		"attr":  "memory_key=" + memoryKey,
		"limit": promptLookupLimit,
	})
	if err != nil {
		return nil, false, err
	}
	hits := hitsFrom(body)
	incomplete := len(hits) >= promptLookupLimit
	out := make([]Note, 0, len(hits))
	for _, hit := range hits {
		if hit.QN == "" || !strings.HasPrefix(hit.QN, c.memory+"//") {
			continue
		}
		if hit.Kind != "" && !strings.EqualFold(hit.Kind, "Memory") {
			continue
		}
		node, nerr := c.callOnce(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return nil, incomplete, nerr
		}
		out = append(out, noteFromFullNode(node))
	}
	return out, incomplete, nil
}

// RememberPrompt writes one prompt note with ttl never. It does not look up
// an existing note, does not retry, and does not forget. The caller confirms
// absence before calling it.
func (c *Client) RememberPrompt(ctx context.Context, text, title, attrs string) (Remembered, error) {
	if strings.TrimSpace(text) == "" {
		return Remembered{}, errors.New("prompt text is empty")
	}
	if err := c.Discover(ctx); err != nil {
		return Remembered{}, err
	}
	if err := c.WriteAllowed(); err != nil {
		return Remembered{}, err
	}
	args := map[string]any{"text": text, "ttl": "never"}
	if title != "" {
		args["title"] = title
	}
	if attrs != "" {
		args["attrs"] = attrs
	}
	body, err := c.callOnce(ctx, toolRemember, args)
	if err != nil {
		return Remembered{}, err
	}
	got := Remembered{
		Map:     stringField(body, "map"),
		QN:      stringField(body, "qn"),
		Expires: stringField(body, "expires"),
	}
	if got.Map != c.memory {
		return got, fmt.Errorf("remember wrote map %q, want %q", got.Map, c.memory)
	}
	return got, nil
}

// SearchMemory reads the configured memory map once per call.
// limit is clamped to 1..8. Each hit is one get_graph_node, and each RPC
// takes the session lock on its own. A hit outside the memory map is omitted.
// The note text is returned for the caller to project; this method does not
// decide which text is trusted.
func (c *Client) SearchMemory(ctx context.Context, query, attr string, limit int) ([]Note, error) {
	if c == nil {
		return nil, errors.New("x-ray client is not configured")
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query is required")
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 8 {
		limit = 8
	}
	if err := c.Discover(ctx); err != nil {
		return nil, err
	}
	args := map[string]any{
		"query": query,
		"map":   c.memory,
		"kind":  "Memory",
		"limit": limit,
	}
	if strings.TrimSpace(attr) != "" {
		args["attr"] = attr
	}
	body, err := c.callOnce(ctx, toolSearch, args)
	if err != nil {
		return nil, err
	}
	var out []Note
	for _, hit := range hitsFrom(body) {
		if len(out) >= limit {
			break
		}
		if !strings.HasPrefix(hit.QN, c.memory+"//") {
			continue
		}
		node, nerr := c.callOnce(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return nil, nerr
		}
		out = append(out, noteFromNode(node))
	}
	return out, nil
}

// Recall reads session notes. An empty query lists the newest. A query ranks
// them. recall does not take a map; the server reads its own memory map.
func (c *Client) Recall(ctx context.Context, query string, limit int) ([]Note, error) {
	args := map[string]any{}
	if strings.TrimSpace(query) != "" {
		args["query"] = query
	}
	if limit > 0 {
		args["limit"] = limit
	}
	body, err := c.callRead(ctx, toolRecall, args)
	if err != nil {
		return nil, err
	}
	return notesFrom(body), nil
}

// ListCatalog reads service nodes from the catalog map. Each hit is one
// exact get_graph_node. The page stops at 100. forget and update_code_graph
// are not called.
func (c *Client) ListCatalog(ctx context.Context, limit int) ([]Service, error) {
	if c == nil {
		return nil, errors.New("x-ray client is not configured")
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	if err := c.Discover(ctx); err != nil {
		return nil, err
	}
	body, err := c.callOnce(ctx, toolSearch, map[string]any{
		"query": "service",
		"map":   c.catalog,
		"kind":  "Service",
		"limit": limit,
	})
	if err != nil {
		return nil, err
	}
	var out []Service
	for _, hit := range hitsFrom(body) {
		if hit.QN == "" || !strings.HasPrefix(hit.QN, c.catalog+"//") {
			continue
		}
		node, nerr := c.callOnce(ctx, toolGetNode, map[string]any{"qn": hit.QN})
		if nerr != nil {
			return out, nerr
		}
		svc, ok := catalogService(node)
		if !ok {
			continue
		}
		out = append(out, svc)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (c *Client) callRead(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	backoffs := c.backoffs
	if len(backoffs) == 0 {
		backoffs = readBackoffs
	}
	var last error
	for i, wait := range backoffs {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		body, err := c.callOnce(ctx, tool, args)
		if err == nil {
			return body, nil
		}
		last = err
		if errors.Is(err, mcpclient.ErrToolFailed) || errors.Is(err, mcpclient.ErrNotConnected) {
			return nil, err
		}
		if i == len(backoffs)-1 {
			break
		}
	}
	return nil, last
}

func (c *Client) callOnce(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	if tool == toolForget || tool == toolUpdate {
		return nil, fmt.Errorf("refusing to call %s", tool)
	}
	return c.callRaw(ctx, tool, args)
}

func (c *Client) callRaw(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	if c == nil || c.caller == nil {
		return nil, errors.New("x-ray client is not configured")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	res, err := c.caller.CallTool(ctx, c.server, tool, args)
	if err != nil {
		return nil, err
	}
	return decodeResult(res)
}

// ForgetDerived removes one reflection note after the caller has read back a successor.
// The node must be type=reflection, carry this memory_key, and live in the memory map.
func (c *Client) ForgetDerived(ctx context.Context, qn, memoryKey string) error {
	qn = strings.TrimSpace(qn)
	memoryKey = strings.TrimSpace(memoryKey)
	if c == nil {
		return errors.New("x-ray client is not configured")
	}
	if qn == "" || memoryKey == "" || !strings.HasPrefix(memoryKey, "reflection:") {
		return errors.New("derived forget requires a reflection qn and memory_key")
	}
	if c.memory == "" || !strings.HasPrefix(qn, c.memory+"//") {
		return errors.New("derived forget qn is outside the memory map")
	}
	if err := c.Discover(ctx); err != nil {
		return err
	}
	if err := c.WriteAllowed(); err != nil {
		return err
	}
	c.mu.Lock()
	hasForget := c.tools[toolForget] != ""
	c.mu.Unlock()
	if !hasForget {
		return errors.New("x-ray server has no forget tool")
	}
	body, err := c.callRaw(ctx, toolGetNode, map[string]any{"qn": qn})
	if err != nil {
		return err
	}
	note := noteFromFullNode(body)
	if note.QN == "" {
		note.QN = qn
	}
	if note.QN != qn || note.Attrs["type"] != "reflection" || note.Attrs["memory_key"] != memoryKey {
		return errors.New("refusing to forget a note that is not this derived key")
	}
	_, err = c.callRaw(ctx, toolForget, map[string]any{"qn": qn})
	return err
}

// ForgetUsageNote removes one usage note. The node is read first. The call
// is refused unless the node is type=usage, carries this usage_key, and its
// qn is in the configured memory map. This is not a general forget.
func (c *Client) ForgetUsageNote(ctx context.Context, qn, usageKey string) error {
	qn = strings.TrimSpace(qn)
	usageKey = strings.TrimSpace(usageKey)
	if c == nil {
		return errors.New("x-ray client is not configured")
	}
	if qn == "" || usageKey == "" {
		return errors.New("usage forget requires qn and usage_key")
	}
	if c.memory == "" || !strings.HasPrefix(qn, c.memory+"//") {
		return errors.New("usage forget qn is outside the memory map")
	}
	if err := c.Discover(ctx); err != nil {
		return err
	}
	if err := c.WriteAllowed(); err != nil {
		return err
	}
	c.mu.Lock()
	hasForget := c.tools[toolForget] != ""
	c.mu.Unlock()
	if !hasForget {
		return errors.New("x-ray server has no forget tool")
	}
	body, err := c.callRaw(ctx, toolGetNode, map[string]any{"qn": qn})
	if err != nil {
		return err
	}
	note := noteFromFullNode(body)
	if note.QN == "" {
		note.QN = qn
	}
	if note.QN != qn || note.Attrs["type"] != "usage" || note.Attrs["usage_key"] != usageKey {
		return errors.New("refusing to forget a note that is not this usage key")
	}
	_, err = c.callRaw(ctx, toolForget, map[string]any{"qn": qn})
	return err
}

func isNodeMissing(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "node not found")
}
