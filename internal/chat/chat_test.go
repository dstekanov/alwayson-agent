package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/mcp/route"
	"github.com/dstekanov/alwayson-learn/internal/prompt"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

type scriptModel struct {
	calls int
	err   error
}

func (m *scriptModel) Generate(_ context.Context, req gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.calls++
	if m.err != nil {
		return gemini.GenerateResult{}, m.err
	}
	if !stringsContains(req.System, "Compiled contract") || stringsContains(req.System, "remember") && stringsContains(req.System, "call only") {
		// The contract forbids write tools. The prompt may mention the word remember
		// when telling the model it cannot remember. That is allowed.
	}
	for _, tool := range req.Tools {
		if tool.Name == "remember" || tool.Name == "forget" {
			return gemini.GenerateResult{}, errors.New("write tool offered")
		}
	}
	if m.calls == 1 {
		return gemini.GenerateResult{
			ReportedModel: "models/gemini-3-flash-preview",
			Calls: []gemini.FunctionCall{{
				ID: "c1", Name: "get_dependencies", Args: map[string]any{"name": "web-0", "direction": "down", "depth": float64(1)},
			}},
			InputTokens:  20,
			OutputTokens: 8,
			UsageKnown:   true,
		}, nil
	}
	return gemini.GenerateResult{
		ReportedModel: "models/gemini-3-flash-preview",
		Text:          "web-0 depends on `payments`.",
		InputTokens:   40,
		OutputTokens:  12,
		UsageKnown:    true,
	}, nil
}

func stringsContains(s, part string) bool {
	return len(s) >= len(part) && (s == part || len(part) == 0 || (len(s) > 0 && contains(s, part)))
}

func contains(s, part string) bool {
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

type memTools struct {
	name string
	args map[string]any
}

func (m *memTools) Call(_ context.Context, name string, args map[string]any) (map[string]any, error) {
	m.name = name
	m.args = args
	if name != "get_dependencies" {
		return nil, errors.New("unexpected tool")
	}
	return map[string]any{"service": "web-0", "downstream": []any{map[string]any{"name": "payments", "distance": 1}}, "source": "file"}, nil
}

type okPrompt struct{}

func (okPrompt) Load(context.Context) (prompt.Loaded, error) {
	return prompt.Loaded{Status: prompt.StatusOK, Text: "version: p10-1\napproved", Version: "p10-1", Hash: "abc"}, nil
}

type badPrompt struct{ status prompt.Status }

func (p badPrompt) Load(context.Context) (prompt.Loaded, error) {
	return prompt.Loaded{Status: p.status}, errors.New(string(p.status))
}

func TestDependencyQuestionCallsTheTool(t *testing.T) {
	model := &scriptModel{}
	tools := &memTools{}
	engine := &Engine{Model: model, Name: "gemini-3-flash-preview", Tools: tools, Prompts: okPrompt{}, Log: zerolog.Nop()}
	var events []Event
	err := engine.Run(context.Background(), []Message{{Role: "user", Text: "what does web-0 depend on?"}}, func(ev Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if tools.name != "get_dependencies" || tools.args["name"] != "web-0" || tools.args["direction"] != "down" {
		t.Fatalf("tool = %s %+v", tools.name, tools.args)
	}
	if len(events) != 3 || events[0].Type != "tool" || events[1].Type != "text" || events[1].Text == "" || events[2].Type != "done" {
		t.Fatalf("events = %+v", events)
	}
	if events[2].Model != "models/gemini-3-flash-preview" || events[2].InputTokens != 60 || events[2].OutputTokens != 20 {
		t.Fatalf("done = %+v", events[2])
	}
	if model.calls != 2 {
		t.Fatalf("model calls = %d", model.calls)
	}
}

func TestUnverifiedPromptDoesNotCallTheModel(t *testing.T) {
	model := &scriptModel{}
	engine := &Engine{Model: model, Name: "gemini-3-flash-preview", Tools: &memTools{}, Prompts: badPrompt{status: prompt.StatusUnverified}, Log: zerolog.Nop()}
	var got Event
	if err := engine.Run(context.Background(), []Message{{Role: "user", Text: "hello"}}, func(ev Event) error {
		got = ev
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 || got.Type != "error" || got.Text != "chat prompt is unverified" {
		t.Fatalf("event = %+v calls=%d", got, model.calls)
	}
}

func TestDisallowedToolIsNotExecuted(t *testing.T) {
	model := &scriptModel{}
	model.err = nil
	tools := &rejectTools{}
	engine := &Engine{Model: &writeModel{}, Name: "gemini-3-flash-preview", Tools: tools, Prompts: okPrompt{}, Log: zerolog.Nop()}
	var sawError bool
	_ = engine.Run(context.Background(), []Message{{Role: "user", Text: "save a note"}}, func(ev Event) error {
		if ev.Type == "text" && ev.Text == "refused" {
			sawError = true
		}
		return nil
	})
	if tools.called {
		t.Fatal("disallowed tool reached the handler")
	}
	if !sawError {
		t.Fatal("model was not told the result")
	}
	_ = model
}

type writeModel struct{ calls int }

func (m *writeModel) Generate(context.Context, gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.calls++
	if m.calls == 1 {
		return gemini.GenerateResult{Calls: []gemini.FunctionCall{{ID: "w", Name: "remember", Args: map[string]any{"text": "secret"}}}}, nil
	}
	return gemini.GenerateResult{Text: "refused"}, nil
}

type rejectTools struct{ called bool }

func (r *rejectTools) Call(context.Context, string, map[string]any) (map[string]any, error) {
	r.called = true
	return map[string]any{"wrote": true}, nil
}

type extraDecl struct {
	memTools
	name string
}

func (e *extraDecl) Decls() []gemini.Tool {
	return []gemini.Tool{{Name: e.name, Description: "external", Schema: map[string]any{"type": "object"}}}
}

func (e *extraDecl) Call(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
	if name != e.name {
		return nil, errors.New("unexpected tool")
	}
	return map[string]any{"untrusted": true, "class": "ok", "text": "node a"}, nil
}

func TestExternalDeclarationIsOffered(t *testing.T) {
	model := &scriptModel{}
	model.calls = 0
	tools := &extraDecl{name: "k8s_nodes_top"}
	engine := &Engine{Model: &offerModel{inner: model, want: "k8s_nodes_top"}, Name: "gemini-3-flash-preview", Tools: tools, Prompts: okPrompt{}, Log: zerolog.Nop()}
	var saw string
	err := engine.Run(context.Background(), []Message{{Role: "user", Text: "which nodes"}}, func(ev Event) error {
		if ev.Type == "tool" {
			saw = ev.Tool
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if saw != "k8s_nodes_top" {
		t.Fatalf("tool = %q", saw)
	}
}

// offerModel returns the external tool once, then text. It fails if a write tool is declared.
type offerModel struct {
	inner *scriptModel
	want  string
}

func (m *offerModel) Generate(_ context.Context, req gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.inner.calls++
	found := false
	for _, tool := range req.Tools {
		if tool.Name == "remember" || tool.Name == "forget" || strings.Contains(tool.Name, "delete") {
			return gemini.GenerateResult{}, errors.New("write tool offered")
		}
		if tool.Name == m.want {
			found = true
		}
	}
	if !found {
		return gemini.GenerateResult{}, errors.New("external tool missing")
	}
	if m.inner.calls == 1 {
		return gemini.GenerateResult{Calls: []gemini.FunctionCall{{ID: "c1", Name: m.want}}, UsageKnown: true}, nil
	}
	return gemini.GenerateResult{Text: "one node", UsageKnown: true}, nil
}

func TestNinthToolCallStopsTheLoop(t *testing.T) {
	model := &countingModel{stopAfter: 9}
	engine := &Engine{Model: model, Name: "gemini-3-flash-preview", Tools: &memTools{}, Prompts: okPrompt{}, Log: zerolog.Nop()}
	var toolEvents int
	var stopped string
	err := engine.Run(context.Background(), []Message{{Role: "user", Text: "list workloads"}}, func(ev Event) error {
		switch ev.Type {
		case "tool":
			toolEvents++
		case "error":
			stopped = ev.Text
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if toolEvents != 6 || stopped != "chat turn loop stopped" || model.calls != 6 {
		t.Fatalf("tools=%d stopped=%q model=%d", toolEvents, stopped, model.calls)
	}
}

type countingModel struct {
	stopAfter int
	calls     int
}

func (m *countingModel) Generate(context.Context, gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.calls++
	if m.calls <= m.stopAfter {
		return gemini.GenerateResult{Calls: []gemini.FunctionCall{{ID: "c", Name: "get_dependencies", Args: map[string]any{"name": "web-0", "direction": "down"}}}}, nil
	}
	return gemini.GenerateResult{Text: "done"}, nil
}

func TestHistoryIsCapped(t *testing.T) {
	long := strings.Repeat("я", 4001)
	messages := make([]Message, 13)
	for i := range messages {
		messages[i] = Message{Role: "user", Text: "m"}
	}
	messages[12].Text = long
	messages = append(messages, Message{Role: "user", Text: "   "})
	model := &captureModel{}
	engine := &Engine{Model: model, Name: "gemini-3-flash-preview", Tools: &memTools{}, Prompts: okPrompt{}, Log: zerolog.Nop()}
	if err := engine.Run(context.Background(), messages, func(Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(model.turns) != 11 || len([]rune(model.turns[10].Text)) != maxRunes {
		t.Fatalf("turns=%d last=%d", len(model.turns), len([]rune(model.turns[len(model.turns)-1].Text)))
	}
}

type captureModel struct {
	turns []gemini.Turn
}

func (m *captureModel) Generate(_ context.Context, req gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.turns = append([]gemini.Turn(nil), req.Turns...)
	return gemini.GenerateResult{Text: "ok"}, nil
}

func TestCollidingUpstreamNameStaysOnTheInternalTool(t *testing.T) {
	inner := &issueTools{}
	src := &routeFake{tools: map[string][]client.ToolInfo{
		"get": {{Name: "issues", ReadOnly: true, InputSchema: map[string]any{"type": "object"}}},
	}}
	up := route.New(src, route.Options{Allow: map[string][]string{"get": {"issues"}}})
	engine := &Engine{
		Model: &collisionModel{}, Name: "gemini-3-flash-preview",
		Tools: Routed{Inner: inner, Up: up}, Prompts: okPrompt{}, Log: zerolog.Nop(),
	}
	var offered bool
	err := engine.Run(context.Background(), []Message{{Role: "user", Text: "list issues"}}, func(ev Event) error {
		if ev.Type == "tool" && ev.Tool == "get_issues" {
			offered = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !offered || inner.name != "get_issues" || len(src.calls) != 0 {
		t.Fatalf("offered=%v inner=%s upstream=%v", offered, inner.name, src.calls)
	}
}

type issueTools struct{ name string }

func (m *issueTools) Call(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
	m.name = name
	if name != "get_issues" {
		return nil, errors.New("unexpected tool")
	}
	return map[string]any{"issues": []any{}}, nil
}

type collisionModel struct{ calls int }

func (m *collisionModel) Generate(_ context.Context, req gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.calls++
	for _, tool := range req.Tools {
		if tool.Name == "get_issues" && !strings.Contains(tool.Description, "List issues") {
			return gemini.GenerateResult{}, errors.New("upstream replaced get_issues")
		}
	}
	if m.calls == 1 {
		return gemini.GenerateResult{Calls: []gemini.FunctionCall{{ID: "c", Name: "get_issues"}}}, nil
	}
	return gemini.GenerateResult{Text: "iss-1"}, nil
}

type routeFake struct {
	tools map[string][]client.ToolInfo
	calls []string
}

func (f *routeFake) Servers() []string { return []string{"get"} }

func (f *routeFake) ListTools(_ context.Context, server string) ([]client.ToolInfo, error) {
	return append([]client.ToolInfo(nil), f.tools[server]...), nil
}

func (f *routeFake) CallTool(_ context.Context, server, tool string, _ map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, server+"/"+tool)
	return nil, errors.New("upstream should not run")
}

func TestCancelDoesNotEmitDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	engine := &Engine{Model: &scriptModel{err: context.Canceled}, Name: "gemini-3-flash-preview", Tools: &memTools{}, Prompts: okPrompt{}, Log: zerolog.Nop()}
	var got Event
	_ = engine.Run(ctx, []Message{{Role: "user", Text: "hello"}}, func(ev Event) error {
		got = ev
		return nil
	})
	if got.Type != "error" || got.Text != "chat cancelled" {
		t.Fatalf("event = %+v", got)
	}
}

func TestOperatorCommandBeforeModel(t *testing.T) {
	model := &scriptModel{}
	engine := &Engine{
		Model: model,
		Name:  "gemini-3-flash-preview",
		Tools: &memTools{},
		Prompts: okPrompt{},
		Log:   zerolog.Nop(),
		OperatorCommand: func(input string) (string, bool) {
			if input == "cluster report status" {
				return "completed: actor report", true
			}
			return "", false
		},
	}
	var got Event
	if err := engine.Run(context.Background(), []Message{{Role: "user", Text: "cluster report status"}}, func(ev Event) error {
		if ev.Type == "text" {
			got = ev
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 || got.Text != "completed: actor report" {
		t.Fatalf("calls=%d event=%+v", model.calls, got)
	}
}

func TestChatCapStopsBeforeGenerate(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	tr := usage.New(usage.Config{Defaults: usage.Limit{RPM: 1}, Now: func() time.Time { return now }, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3-flash-preview", usage.ComponentChat, 0)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, usage.Actual{})
	model := &scriptModel{}
	engine := &Engine{Model: model, Name: "gemini-3-flash-preview", Tools: &memTools{}, Prompts: okPrompt{}, Usage: tr, Log: zerolog.Nop()}
	var got Event
	if err := engine.Run(context.Background(), []Message{{Role: "user", Text: "hello"}}, func(ev Event) error {
		got = ev
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 || got.Type != "error" || !strings.Contains(got.Text, "model cap reached") {
		t.Fatalf("calls=%d event=%+v", model.calls, got)
	}
	if tr.Snapshot().Models[0].Requests != 1 {
		t.Fatalf("requests = %d", tr.Snapshot().Models[0].Requests)
	}
}
