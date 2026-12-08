package xray

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

func TestCatalogQNUsesServicemapShape(t *testing.T) {
	got := CatalogQN("catalog", "web-0")
	if got != "catalog//catalog.catalog.json::web-0" {
		t.Fatalf("qn = %s", got)
	}
}

func TestLookupKnownNodeReadsAttrsAndEdges(t *testing.T) {
	caller := &fakeCaller{connected: true, tools: sessionTools("session")}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		if tool != toolGetNode {
			t.Fatalf("tool %s", tool)
		}
		if args["qn"] != "catalog//catalog.catalog.json::web-0" {
			t.Fatalf("qn %v", args["qn"])
		}
		return jsonResult(map[string]any{
			"qn":    args["qn"],
			"kind":  "Service",
			"title": "web-0",
			"attrs": map[string]any{"tier": "1", "team": "learn", "blast_radius": "0.4"},
			"calls": []any{"catalog//catalog.catalog.json::payments"},
		}), nil
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	svc, err := client.Lookup(context.Background(), "web-0")
	if err != nil {
		t.Fatal(err)
	}
	if svc == nil || !svc.TierKnown || svc.Tier != 1 || svc.Team != "learn" || !svc.BlastKnown || svc.Blast != 0.4 {
		t.Fatalf("service = %+v", svc)
	}
	if len(svc.Calls) != 1 || svc.Calls[0] != "payments" {
		t.Fatalf("calls = %v", svc.Calls)
	}
}

func TestLookupMissingAndUnrelatedNamesStayUnknown(t *testing.T) {
	caller := &fakeCaller{connected: true}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		return nil, fmt.Errorf("%w: node not found: %v", mcpclient.ErrToolFailed, args["qn"])
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	for _, name := range []string{"missing-0", "learn"} {
		svc, err := client.Lookup(context.Background(), name)
		if err != nil || svc != nil {
			t.Fatalf("%s -> %+v %v", name, svc, err)
		}
	}
}

func TestLookupRejectsANodeWhoseNameDoesNotMatch(t *testing.T) {
	caller := &fakeCaller{connected: true}
	caller.fn = func(string, map[string]any) (*mcp.CallToolResult, error) {
		return jsonResult(map[string]any{"qn": "catalog//catalog.catalog.json::web", "title": "web", "kind": "Service"}), nil
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	svc, err := client.Lookup(context.Background(), "web-0")
	if err != nil || svc != nil {
		t.Fatalf("svc=%+v err=%v", svc, err)
	}
}

func TestWriteRefusedWhenServerOwnsAnotherMap(t *testing.T) {
	caller := &fakeCaller{connected: true, tools: sessionTools("other")}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	if err := client.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.WriteAllowed(); err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatalf("write gate = %v", err)
	}
	if _, err := client.RememberOnce(context.Background(), "text", "title", "evidence=uid"); err == nil {
		t.Fatal("remember was allowed")
	}
	if len(caller.calls) != 0 {
		t.Fatalf("calls = %+v", caller.calls)
	}
}

func TestPromptReadUsesTheFullNodeAndOneAttempt(t *testing.T) {
	caller := &fakeCaller{connected: true, tools: sessionTools("session")}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		switch tool {
		case toolSearch:
			if args["attr"] != "memory_key=prompt:reflection-system-prompt" || args["map"] != "session" || args["limit"] != promptLookupLimit {
				t.Fatalf("search args = %+v", args)
			}
			return jsonResult(map[string]any{"results": []any{
				map[string]any{"qn": "session//memory/p", "kind": "Memory", "preview": "version: forged\npreview prose"},
			}}), nil
		case toolGetNode:
			return jsonResult(map[string]any{
				"qn":      args["qn"],
				"kind":    "Memory",
				"preview": "version: forged\npreview prose",
				"content": "version: p07-1\nfull prompt body",
				"attrs": map[string]any{
					"type": "prompt", "workspace": "global", "memory_key": "prompt:reflection-system-prompt",
				},
			}), nil
		default:
			t.Fatalf("tool %s", tool)
			return nil, nil
		}
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	notes, incomplete, err := client.FindPromptNotes(context.Background(), "prompt:reflection-system-prompt")
	if err != nil || incomplete || len(notes) != 1 || notes[0].Text != "version: p07-1\nfull prompt body" {
		t.Fatalf("notes=%+v incomplete=%v err=%v", notes, incomplete, err)
	}
	if strings.Contains(notes[0].Text, "preview prose") {
		t.Fatal("preview was used as the prompt")
	}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		if tool == toolGetNode {
			return nil, errors.New("node down")
		}
		return jsonResult(map[string]any{"results": []any{map[string]any{"qn": "session//memory/p", "kind": "Memory"}}}), nil
	}
	before := len(caller.calls)
	if _, _, err := client.FindPromptNotes(context.Background(), "prompt:reflection-system-prompt"); err == nil {
		t.Fatal("node error was ignored")
	}
	gets := 0
	for _, call := range caller.calls[before:] {
		if call.tool == toolGetNode {
			gets++
		}
		if call.tool == toolForget || call.tool == toolUpdate {
			t.Fatalf("mutator called: %s", call.tool)
		}
	}
	if gets != 1 {
		t.Fatalf("get attempts = %d", gets)
	}
}

func TestRememberPromptSetsNeverAndDoesNotForget(t *testing.T) {
	caller := &fakeCaller{connected: true, tools: sessionTools("session")}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		if tool != toolRemember {
			t.Fatalf("tool %s", tool)
		}
		if args["ttl"] != "never" || args["text"] != "version: p07-1\nbody" {
			t.Fatalf("args = %+v", args)
		}
		return jsonResult(map[string]any{"map": "session", "qn": "session//memory/p"}), nil
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	got, err := client.RememberPrompt(context.Background(), "version: p07-1\nbody", "system prompt", "type=prompt,workspace=global,memory_key=prompt:reflection-system-prompt")
	if err != nil || got.QN != "session//memory/p" || got.Map != "session" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %+v", caller.calls)
	}
}

func TestParseBlastStaysUnknownForMalformedValues(t *testing.T) {
	for _, value := range []string{"", "nope", "NaN", "Inf", "-0.1", "1.5", "40"} {
		if blast, ok := parseBlast(value); ok {
			t.Fatalf("parseBlast(%q) = %v", value, blast)
		}
	}
	blast, ok := parseBlast("0.4")
	if !ok || blast != 0.4 {
		t.Fatalf("parseBlast(0.4) = %v %v", blast, ok)
	}
	blast, ok = parseBlast("0")
	if !ok || blast != 0 {
		t.Fatalf("parseBlast(0) = %v %v", blast, ok)
	}
}

func TestEvidenceMatchIsExactAndIgnoresACloserSemanticHit(t *testing.T) {
	const (
		workspace = "kind-alwayson-learn"
		cluster   = "https://127.0.0.1:62961"
		uid       = "uid-1"
	)
	caller := &fakeCaller{connected: true, tools: sessionTools("session")}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		switch tool {
		case toolSearch:
			if args["attr"] != "evidence="+uid || args["map"] != "session" {
				t.Fatalf("search = %+v", args)
			}
			return jsonResult(map[string]any{
				"results": []any{
					map[string]any{"qn": "session//memory/semantic.md::semantic", "kind": "Memory", "score": 0.99},
					map[string]any{"qn": "session//memory/exact.md::exact", "kind": "Memory", "score": 0.01},
				},
			}), nil
		case toolGetNode:
			qn := args["qn"].(string)
			if strings.Contains(qn, "semantic") {
				return jsonResult(map[string]any{
					"qn": qn, "kind": "Memory", "title": "a similar warning",
					"attrs": map[string]any{"type": "event", "evidence": uid, "workspace": "other", "cluster": cluster},
				}), nil
			}
			return jsonResult(map[string]any{
				"qn": qn, "kind": "Memory", "title": "exact",
				"attrs": map[string]any{"type": "event", "evidence": uid, "workspace": workspace, "cluster": cluster},
			}), nil
		default:
			t.Fatalf("unexpected %s", tool)
			return nil, nil
		}
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	found, err := client.EvidenceExists(context.Background(), workspace, cluster, uid)
	if err != nil || !found {
		t.Fatalf("exact match = %v %v", found, err)
	}
	caller.fn = func(tool string, args map[string]any) (*mcp.CallToolResult, error) {
		if tool == toolSearch {
			return jsonResult(map[string]any{
				"results": []any{map[string]any{"qn": "session//memory/other.md::other", "kind": "Memory"}},
			}), nil
		}
		return jsonResult(map[string]any{
			"qn": args["qn"], "kind": "Memory",
			"attrs": map[string]any{"type": "event", "evidence": uid, "workspace": "other", "cluster": cluster},
		}), nil
	}
	found, err = client.EvidenceExists(context.Background(), workspace, cluster, uid)
	if err != nil || found {
		t.Fatalf("other workspace matched: %v %v", found, err)
	}
	found, err = client.IssueNoteExists(context.Background(), "proc-a", "iss-1", workspace, cluster, uid)
	if err != nil || found {
		t.Fatalf("event note matched an issue note: %v %v", found, err)
	}
}

func TestReadRetriesThenSucceeds(t *testing.T) {
	caller := &fakeCaller{connected: true}
	tries := 0
	caller.fn = func(string, map[string]any) (*mcp.CallToolResult, error) {
		tries++
		if tries == 1 {
			return nil, errors.New("temporary outage")
		}
		return jsonResult(map[string]any{"qn": CatalogQN("catalog", "web-0"), "title": "web-0", "kind": "Service"}), nil
	}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	client.backoffs = []time.Duration{0, 0}
	svc, err := client.Lookup(context.Background(), "web-0")
	if err != nil || svc == nil || svc.Name != "web-0" {
		t.Fatalf("svc=%+v err=%v tries=%d", svc, err, tries)
	}
	if tries != 2 {
		t.Fatalf("tries = %d", tries)
	}
}

func TestCallOnceDoesNotOverlapTheSession(t *testing.T) {
	var current, max atomic.Int32
	caller := &fakeCaller{connected: true, fn: func(string, map[string]any) (*mcp.CallToolResult, error) {
		n := current.Add(1)
		for {
			old := max.Load()
			if n <= old || max.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		current.Add(-1)
		return jsonResult(map[string]any{}), nil
	}}
	client := New(caller, "xray", "catalog", "session", zerolog.Nop())
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = client.callOnce(context.Background(), toolRecall, map[string]any{"query": "web-0"})
		}()
	}
	wg.Wait()
	if max.Load() != 1 {
		t.Fatalf("overlapping calls = %d", max.Load())
	}
}

func TestRefusesForgetAndUpdate(t *testing.T) {
	client := New(&fakeCaller{connected: true}, "xray", "catalog", "session", zerolog.Nop())
	for _, tool := range []string{toolForget, toolUpdate} {
		if _, err := client.callOnce(context.Background(), tool, map[string]any{}); err == nil {
			t.Fatalf("%s was called", tool)
		}
	}
}

type recordedCall struct {
	tool string
	args map[string]any
}

type fakeCaller struct {
	connected bool
	tools     []mcpclient.ToolInfo
	calls     []recordedCall
	fn        func(tool string, args map[string]any) (*mcp.CallToolResult, error)
}

func (f *fakeCaller) HasServer(string) bool { return f.connected }

func (f *fakeCaller) ListTools(context.Context, string) ([]mcpclient.ToolInfo, error) {
	return f.tools, nil
}

func (f *fakeCaller) CallTool(_ context.Context, _, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, recordedCall{tool: tool, args: args})
	if f.fn == nil {
		return jsonResult(map[string]any{}), nil
	}
	return f.fn(tool, args)
}

func TestOwnedMemoryMapReadsSessionAndTenantDescriptions(t *testing.T) {
	session, err := ownedMemoryMap(`Write one note into your own notes (the "session" map) so a later conversation can recall it.`)
	if err != nil || session != "session" {
		t.Fatalf("session = %q %v", session, err)
	}
	tenant, err := ownedMemoryMap(`Save to the shared memory map "mem.p19a", in one of two forms.`)
	if err != nil || tenant != "mem.p19a" {
		t.Fatalf("tenant = %q %v", tenant, err)
	}
	if _, err := ownedMemoryMap("remember something"); err == nil {
		t.Fatal("an unnamed description was accepted")
	}
}

func sessionTools(memoryMap string) []mcpclient.ToolInfo {
	return []mcpclient.ToolInfo{
		{Name: toolSearch, Description: "search"},
		{Name: toolGetNode, Description: "node"},
		{Name: toolRecall, Description: "recall"},
		{Name: toolRemember, Description: "Write one note into your own notes (the \"" + memoryMap + "\" map) so a later conversation can recall it."},
	}
}

func jsonResult(body any) *mcp.CallToolResult {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
}
