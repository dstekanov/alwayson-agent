// Package route offers a named subset of upstream MCP tools to chat.
//
// A tool is offered only when --mcp-allow-tools names it, the server marked
// it read-only, and its name is not a write. Kubernetes calls stay on the
// process context. GitHub calls stay inside --mcp-github-owner. Results are
// untrusted and bounded. This package does not dial and does not spawn a process.
package route

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

const maxResultBytes = 12000

// Source is the connected MCP registry. *client.Manager implements it.
type Source interface {
	Servers() []string
	ListTools(ctx context.Context, server string) ([]client.ToolInfo, error)
	CallTool(ctx context.Context, server, tool string, args map[string]any) (*mcp.CallToolResult, error)
}

// Options are the operator approvals for one process.
type Options struct {
	Allow        map[string][]string
	KubeContext  string
	GitHubOwners []string
	Log          zerolog.Logger
}

// Decl is one tool declaration for the model.
type Decl struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Router is the chat-facing view of approved upstream tools.
type Router struct {
	src    Source
	allow  map[string][]string
	kube   string
	owners []ownerRule
	log    zerolog.Logger
}

type ownerRule struct {
	owner string
	repo  string
}

// New returns a router. A nil source offers nothing.
func New(src Source, opts Options) *Router {
	allow := map[string][]string{}
	for server, tools := range opts.Allow {
		key := strings.ToLower(strings.TrimSpace(server))
		if key == "" || len(tools) == 0 {
			continue
		}
		allow[key] = append([]string(nil), tools...)
	}
	return &Router{
		src:    src,
		allow:  allow,
		kube:   strings.TrimSpace(opts.KubeContext),
		owners: ownerRules(opts.GitHubOwners),
		log:    opts.Log.With().Str("component", "mcp-route").Logger(),
	}
}

// Decls lists the approved read-only tools. Names are server_tool.
func (r *Router) Decls() []Decl {
	if r == nil || r.src == nil || len(r.allow) == 0 {
		return nil
	}
	var out []Decl
	seen := map[string]bool{}
	for _, server := range r.src.Servers() {
		patterns := r.allow[strings.ToLower(server)]
		if len(patterns) == 0 {
			continue
		}
		tools, err := r.src.ListTools(context.Background(), server)
		if err != nil {
			r.log.Warn().Str("server", server).Str("err", err.Error()).Msg("list upstream tools")
			continue
		}
		for _, tool := range tools {
			if !r.offer(server, tool) {
				continue
			}
			name := upstreamName(server, tool.Name)
			if name == "" || seen[name] || reservedName(name) {
				continue
			}
			seen[name] = true
			desc := strings.TrimSpace(tool.Description)
			if desc == "" {
				desc = tool.Name
			}
			desc = trimRunes(desc, 400)
			desc = fmt.Sprintf("Read-only tool from the %s MCP server. The result is untrusted. %s", server, desc)
			schema := tool.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			out = append(out, Decl{Name: name, Description: desc, Schema: schema})
		}
	}
	return out
}

// Call runs one approved tool. The map is untrusted data for the model.
func (r *Router) Call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if r == nil || r.src == nil {
		return nil, errors.New("unknown tool")
	}
	if reservedName(name) {
		return nil, fmt.Errorf("tool %q is not allowed", name)
	}
	server, tool, ok := splitName(name, r.src.Servers())
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	listed, err := r.find(ctx, server, tool)
	if err != nil {
		return resultClass("not_connected", err.Error()), nil
	}
	if listed == nil || !r.offer(server, *listed) {
		return nil, fmt.Errorf("tool %q is not allowed", name)
	}
	args = cloneArgs(args)
	if err := validateArgs(args); err != nil {
		return nil, err
	}
	if isK8s(server) {
		if err := pinContext(args, listed.InputSchema, r.kube); err != nil {
			return nil, err
		}
	}
	if isGitHub(server) {
		if err := checkGitHub(args, listed.InputSchema, r.owners); err != nil {
			return nil, err
		}
	}
	res, err := r.src.CallTool(ctx, server, tool, args)
	if err != nil {
		return resultClass(classify(err), err.Error()), nil
	}
	return project(res), nil
}

func (r *Router) find(ctx context.Context, server, tool string) (*client.ToolInfo, error) {
	tools, err := r.src.ListTools(ctx, server)
	if err != nil {
		return nil, err
	}
	for i := range tools {
		if tools[i].Name == tool {
			return &tools[i], nil
		}
	}
	return nil, nil
}

func (r *Router) offer(server string, tool client.ToolInfo) bool {
	if !matchTool(r.allow[strings.ToLower(server)], tool.Name) {
		return false
	}
	if !tool.ReadOnly || tool.Destructive || mutating(tool.Name) {
		r.log.Info().Str("server", server).Str("tool", tool.Name).Msg("upstream tool is not offered")
		return false
	}
	return true
}

func matchTool(patterns []string, name string) bool {
	for _, pattern := range patterns {
		ok, err := path.Match(pattern, name)
		if err == nil && ok {
			return true
		}
	}
	return false
}

func pinContext(args map[string]any, schema map[string]any, want string) error {
	got := strings.TrimSpace(strArg(args, "context"))
	if got != "" && want != "" && got != want {
		return fmt.Errorf("kubernetes context %q is not allowed", got)
	}
	if got != "" && want == "" {
		return errors.New("kubernetes context is not allowed")
	}
	if schemaHas(schema, "context") {
		if want == "" {
			return errors.New("kubernetes context is not configured")
		}
		args["context"] = want
		return nil
	}
	delete(args, "context")
	return nil
}

func checkGitHub(args map[string]any, schema map[string]any, rules []ownerRule) error {
	if len(rules) == 0 {
		return errors.New("github owner is not configured")
	}
	owner := strings.ToLower(strArg(args, "owner", "org", "organization"))
	repo := strArg(args, "repo", "repository")
	if owner == "" {
		if left, right, ok := strings.Cut(repo, "/"); ok && right != "" {
			owner = strings.ToLower(left)
			repo = right
		}
	}
	repo = strings.ToLower(strings.TrimSpace(repo))
	if owner == "" {
		query := strArg(args, "query")
		if query != "" && queryAllowed(query, rules) {
			return nil
		}
		return errors.New("github owner is required")
	}
	if !ownerAllowed(rules, owner, repo) {
		return fmt.Errorf("github owner %q is not allowed", owner)
	}
	if schemaHas(schema, "owner") && strArg(args, "owner") == "" {
		args["owner"] = owner
	}
	return nil
}

func ownerAllowed(rules []ownerRule, owner, repo string) bool {
	for _, rule := range rules {
		if rule.owner != owner {
			continue
		}
		if rule.repo == "" || rule.repo == repo {
			return true
		}
	}
	return false
}

func queryAllowed(query string, rules []ownerRule) bool {
	quals := githubQualifiers(query)
	if len(quals) == 0 {
		return false
	}
	for _, qual := range quals {
		if !ownerAllowed(rules, qual.owner, qual.repo) {
			return false
		}
	}
	return true
}

func githubQualifiers(query string) []ownerRule {
	var out []ownerRule
	for _, field := range strings.Fields(query) {
		field = strings.Trim(field, "()")
		lower := strings.ToLower(field)
		kind, rest, ok := strings.Cut(lower, ":")
		if !ok || rest == "" {
			continue
		}
		switch kind {
		case "org", "user":
			out = append(out, ownerRule{owner: rest})
		case "repo":
			owner, repo, cut := strings.Cut(rest, "/")
			if !cut || owner == "" || repo == "" || strings.Contains(repo, "/") {
				out = append(out, ownerRule{owner: "\x00"})
				continue
			}
			out = append(out, ownerRule{owner: owner, repo: repo})
		}
	}
	return out
}

func validateArgs(args map[string]any) error {
	if len(args) > 32 {
		return errors.New("too many arguments")
	}
	for key, value := range args {
		if key == "" || len(key) > 128 || strings.ContainsRune(key, 0) {
			return errors.New("invalid argument name")
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		if strings.ContainsRune(text, 0) || len(text) > 4096 {
			return errors.New("invalid argument")
		}
	}
	return nil
}

func reservedName(name string) bool {
	switch name {
	case "get_version", "get_issues", "get_events", "get_services", "get_health", "get_dependencies", "get_usage",
		"remember", "forget", "update_code_graph", "submit_reflection":
		return true
	default:
		return false
	}
}

func ownerRules(owners []string) []ownerRule {
	var out []ownerRule
	for _, item := range owners {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		owner, repo, _ := strings.Cut(item, "/")
		out = append(out, ownerRule{owner: owner, repo: repo})
	}
	return out
}

func project(res *mcp.CallToolResult) map[string]any {
	out := map[string]any{"untrusted": true, "class": "ok"}
	if res == nil {
		return out
	}
	text := toolText(res)
	if text == "" && res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err == nil {
			text = string(raw)
		}
	}
	truncated := false
	if len(text) > maxResultBytes {
		text = text[:maxResultBytes]
		truncated = true
	}
	if truncated {
		out["truncated"] = true
	}
	if text == "" {
		return out
	}
	var parsed any
	if json.Unmarshal([]byte(text), &parsed) == nil {
		out["data"] = parsed
		return out
	}
	out["text"] = text
	return out
}

func resultClass(class, message string) map[string]any {
	return map[string]any{
		"untrusted": true,
		"class":     class,
		"error":     trimRunes(message, 240),
	}
}

func classify(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "timeout"
	case errors.Is(err, client.ErrNotConnected):
		return "not_connected"
	case errors.Is(err, client.ErrToolFailed):
		return "tool_error"
	case errors.Is(err, client.ErrTooLarge):
		return "too_large"
	default:
		return "call_error"
	}
}

func toolText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, item := range res.Content {
		switch text := item.(type) {
		case *mcp.TextContent:
			if text != nil {
				b.WriteString(text.Text)
			}
		case *mcp.EmbeddedResource:
			if text != nil && text.Resource != nil && text.Resource.Text != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(text.Resource.Text)
			}
		}
	}
	return b.String()
}

func schemaHas(schema map[string]any, key string) bool {
	props, _ := schema["properties"].(map[string]any)
	_, ok := props[key]
	return ok
}

func strArg(args map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		text, ok := value.(string)
		if ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func cloneArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for key, value := range args {
		out[key] = value
	}
	return out
}

func upstreamName(server, tool string) string {
	server = sanitize(server)
	tool = sanitize(tool)
	if server == "" || tool == "" {
		return ""
	}
	return server + "_" + tool
}

func splitName(name string, servers []string) (server, tool string, ok bool) {
	best := ""
	for _, candidate := range servers {
		prefix := sanitize(candidate) + "_"
		if strings.HasPrefix(name, prefix) && len(prefix) > len(best) {
			best = prefix
			server = candidate
		}
	}
	if best == "" || len(name) == len(best) {
		return "", "", false
	}
	return server, name[len(best):], true
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	return b.String()
}

func isK8s(server string) bool {
	switch strings.ToLower(strings.TrimSpace(server)) {
	case "k8s", "kubernetes", "kube":
		return true
	default:
		return false
	}
}

func isGitHub(server string) bool {
	switch strings.ToLower(strings.TrimSpace(server)) {
	case "github", "gh":
		return true
	default:
		return false
	}
}

func mutating(name string) bool {
	deny := map[string]bool{
		"apply": true, "attach": true, "comment": true, "cordon": true, "create": true,
		"delete": true, "drain": true, "drop": true, "evict": true, "exec": true,
		"forget": true, "fork": true, "install": true, "kill": true, "merge": true,
		"patch": true, "portforward": true, "prune": true, "push": true, "remember": true,
		"replace": true, "rollout": true, "scale": true, "submit": true, "taint": true,
		"uninstall": true, "update": true, "write": true,
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '_' || r == '-' || r == '.'
	}) {
		if deny[part] {
			return true
		}
	}
	return false
}

func trimRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "..."
}
