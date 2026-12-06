package route

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

type fake struct {
	tools map[string][]client.ToolInfo
	calls []string
	fail  error
}

func (f *fake) Servers() []string {
	return []string{"k8s", "github"}
}

func (f *fake) ListTools(_ context.Context, server string) ([]client.ToolInfo, error) {
	return append([]client.ToolInfo(nil), f.tools[server]...), nil
}

func (f *fake) CallTool(_ context.Context, server, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, server+"/"+tool)
	if f.fail != nil {
		return nil, f.fail
	}
	if args["context"] == "docker-desktop" {
		t := "context leaked"
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t}}, IsError: true}, errors.New(t)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"items":["ok"]}`}}}, nil
}

func sample() *fake {
	return &fake{tools: map[string][]client.ToolInfo{
		"k8s": {
			{Name: "pods_list", ReadOnly: true, InputSchema: map[string]any{"type": "object", "properties": map[string]any{"namespace": map[string]any{"type": "string"}}}},
			{Name: "pods_delete", ReadOnly: false, Destructive: true},
			{Name: "nodes_top", ReadOnly: true, InputSchema: map[string]any{"type": "object", "properties": map[string]any{"context": map[string]any{"type": "string"}}}},
		},
		"github": {
			{Name: "list_releases", ReadOnly: true, InputSchema: map[string]any{"type": "object", "properties": map[string]any{
				"owner": map[string]any{"type": "string"},
				"repo":  map[string]any{"type": "string"},
			}, "required": []any{"owner", "repo"}}},
			{Name: "create_issue", ReadOnly: false},
		},
	}}
}

func TestDeclsSkipWritesAndUnmarkedTools(t *testing.T) {
	r := New(sample(), Options{
		Allow:        map[string][]string{"k8s": {"pods_*", "nodes_top"}, "github": {"list_releases", "create_issue"}},
		KubeContext:  "kind-alwayson-learn",
		GitHubOwners: []string{"agent-substrate"},
	})
	var names []string
	for _, decl := range r.Decls() {
		names = append(names, decl.Name)
	}
	got := strings.Join(names, ",")
	if got != "k8s_nodes_top,k8s_pods_list,github_list_releases" && got != "k8s_pods_list,k8s_nodes_top,github_list_releases" {
		t.Fatalf("decls = %s", got)
	}
	for _, name := range names {
		if strings.Contains(name, "delete") || strings.Contains(name, "create") {
			t.Fatalf("write tool offered: %s", name)
		}
	}
}

func TestCallPinsContextAndRejectsOtherOwners(t *testing.T) {
	src := sample()
	r := New(src, Options{
		Allow:        map[string][]string{"k8s": {"pods_list", "nodes_top"}, "github": {"list_releases"}},
		KubeContext:  "kind-alwayson-learn",
		GitHubOwners: []string{"agent-substrate/substrate"},
	})
	if _, err := r.Call(context.Background(), "k8s_pods_delete", nil); err == nil {
		t.Fatal("delete was accepted")
	}
	out, err := r.Call(context.Background(), "k8s_nodes_top", map[string]any{"context": "docker-desktop"})
	if err == nil || out != nil {
		t.Fatalf("other context: out=%v err=%v", out, err)
	}
	out, err = r.Call(context.Background(), "k8s_pods_list", map[string]any{"namespace": "alwayson-learn", "context": "kind-alwayson-learn"})
	if err != nil || out["class"] != "ok" {
		t.Fatalf("pods_list out=%v err=%v", out, err)
	}
	if _, err := r.Call(context.Background(), "github_list_releases", map[string]any{"owner": "other", "repo": "substrate"}); err == nil {
		t.Fatal("other owner was accepted")
	}
	out, err = r.Call(context.Background(), "github_list_releases", map[string]any{"owner": "agent-substrate", "repo": "substrate"})
	if err != nil || out["class"] != "ok" {
		t.Fatalf("release out=%v err=%v", out, err)
	}
	if len(src.calls) != 2 {
		t.Fatalf("calls = %v", src.calls)
	}
}

func TestEmbeddedResourceTextIsReturned(t *testing.T) {
	src := sample()
	src.fail = nil
	r := New(src, Options{Allow: map[string][]string{"github": {"list_releases"}}, GitHubOwners: []string{"agent-substrate"}})
	src.tools["github"][0].ReadOnly = true
	// Replace the call result through a one-off source.
	body := &resourceFake{fake: src}
	r.src = body
	out, err := r.Call(context.Background(), "github_list_releases", map[string]any{"owner": "agent-substrate", "repo": "substrate"})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := out["data"].(string)
	text, _ := out["text"].(string)
	joined := data + text
	if !strings.Contains(joined, "atecontroller") {
		t.Fatalf("resource text missing: %#v", out)
	}
}

type resourceFake struct{ *fake }

func (f *resourceFake) CallTool(ctx context.Context, server, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, server+"/"+tool)
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: "downloaded"},
		&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "repo://doc", MIMEType: "text/plain", Text: "publishes atecontroller"}},
	}}, nil
}

func TestToolErrorIsClassified(t *testing.T) {
	src := sample()
	src.fail = client.ErrToolFailed
	r := New(src, Options{Allow: map[string][]string{"k8s": {"pods_list"}}, KubeContext: "kind-alwayson-learn"})
	out, err := r.Call(context.Background(), "k8s_pods_list", nil)
	if err != nil || out["class"] != "tool_error" {
		t.Fatalf("out=%v err=%v", out, err)
	}
}
