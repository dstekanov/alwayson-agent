package reflection

import (
	"context"
	"testing"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
)

func TestReflectionUsesTheSameDependencyWalk(t *testing.T) {
	nodes, err := catalog.LoadFile("../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	store := catalog.NewStore()
	store.Replace(catalog.Snapshot{Source: "file", Map: "catalog", Nodes: nodes})
	runner := New(Config{Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:6443"}, Deps{Catalog: store}, zerolog.Nop())
	proj, platformErr := runner.execTool(context.Background(), ToolCall{
		Name: toolDeps,
		Args: map[string]any{"name": "web-0", "direction": "down", "depth": float64(1)},
	})
	if platformErr || proj.Error != "" || len(proj.Items) != 1 {
		t.Fatalf("proj = %+v platform=%v", proj, platformErr)
	}
	item := proj.Items[0]
	if item.Kind != "dependency" || item.Service != "payments" || item.EvidenceEligible || item.Distance != 1 || item.Source != "file" {
		t.Fatalf("item = %+v", item)
	}
	bad, _ := runner.execTool(context.Background(), ToolCall{Name: toolDeps, Args: map[string]any{"name": "twin", "direction": "sideways"}})
	if bad.Error == "" {
		t.Fatal("bad direction was accepted")
	}
	empty := New(Config{Workspace: "kind-alwayson-learn"}, Deps{}, zerolog.Nop())
	missing, platformErr := empty.execTool(context.Background(), ToolCall{Name: toolDeps, Args: map[string]any{"name": "web-0"}})
	if platformErr || missing.Error != "catalog is not configured" {
		t.Fatalf("missing = %+v platform=%v", missing, platformErr)
	}
}
