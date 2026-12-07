package chat

import (
	"context"
	"errors"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/mcp/route"
)

// Routed calls built-in tools and the approved upstream tools.
type Routed struct {
	Inner Tools
	Up    *route.Router
}

// Call dispatches one read-only tool.
func (r Routed) Call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if !reservedChatTool(name) && r.Up != nil {
		for _, decl := range r.Up.Decls() {
			if decl.Name == name {
				return r.Up.Call(ctx, name, args)
			}
		}
	}
	if r.Inner == nil {
		return nil, errors.New("unknown tool")
	}
	return r.Inner.Call(ctx, name, args)
}

// Decls lists the approved upstream tools for the model.
func (r Routed) Decls() []gemini.Tool {
	if r.Up == nil {
		return nil
	}
	decls := r.Up.Decls()
	out := make([]gemini.Tool, 0, len(decls))
	for _, decl := range decls {
		out = append(out, gemini.Tool{Name: decl.Name, Description: decl.Description, Schema: decl.Schema})
	}
	return out
}

func reservedChatTool(name string) bool {
	switch name {
	case "get_version", "get_issues", "get_events", "get_services", "get_health", "get_dependencies", "get_usage":
		return true
	default:
		return false
	}
}
