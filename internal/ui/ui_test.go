package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
	"google.golang.org/genai"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/chat"
	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/prompt"
)

func TestZeroEventGraphStillRendersCatalog(t *testing.T) {
	nodes, err := catalog.LoadFile("../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	store := catalog.NewStore()
	store.Replace(catalog.Snapshot{Source: "file", Map: "catalog", Nodes: nodes, LoadedAt: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)})
	mux := http.NewServeMux()
	Register(mux, Options{
		Catalog: store,
		Events:  observe.NewEventLog(0),
		Issues:  issue.NewStore(),
		Now:     func() time.Time { return time.Date(2026, 12, 5, 0, 1, 0, 0, time.UTC) },
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/graph", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("csp %q", rec.Header().Get("Content-Security-Policy"))
	}
	var body struct {
		Nodes      []graphNode `json:"nodes"`
		Edges      []graphEdge `json:"edges"`
		EventCount int         `json:"event_count"`
		Stale      bool        `json:"stale"`
		Source     string      `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.EventCount != 0 || body.Stale || body.Source != "file" || len(body.Nodes) != 3 {
		t.Fatalf("graph = %+v", body)
	}
	var from, to string
	for _, node := range body.Nodes {
		if node.Name == "web-0" {
			from = node.ID
			if len(node.Downstream) != 1 || node.Downstream[0] != "payments" {
				t.Fatalf("web-0 = %+v", node)
			}
			if node.Blast == nil || *node.Blast != 0.4 {
				t.Fatalf("web-0 blast = %+v", node.Blast)
			}
		}
		if node.Name == "payments" {
			to = node.ID
			if node.Blast == nil || *node.Blast != 0.1 {
				t.Fatalf("payments blast = %+v", node.Blast)
			}
		}
	}
	if len(body.Edges) != 1 || body.Edges[0].Source != from || body.Edges[0].Target != to {
		t.Fatalf("edges = %+v from %s to %s", body.Edges, from, to)
	}
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "/app.js") {
		t.Fatalf("page %d %s", page.Code, page.Body.String())
	}
	html := page.Body.String()
	if strings.Contains(html, "innerHTML") {
		t.Fatal("page contains innerHTML")
	}
	for _, want := range []string{`id="chat"`, `id="detail"`, `id="health"`, `id="tabs"`, `data-view="graph"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("missing console chrome %s", want)
		}
	}
	if strings.Contains(html, `data-view="health"`) || strings.Contains(html, `data-view="chat"`) {
		t.Fatal("health and chat should not be tabs")
	}
}

func TestServiceFilterQueryIsAList(t *testing.T) {
	tools := &captureTools{}
	mux := http.NewServeMux()
	Register(mux, Options{Tools: tools})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/issues?service=web-0&status=open", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	svc, ok := tools.args["service"].([]string)
	if !ok || len(svc) != 1 || svc[0] != "web-0" {
		t.Fatalf("service = %#v", tools.args["service"])
	}
}

func TestChatSSEUsesTheReadOnlyTool(t *testing.T) {
	tools := &recordTools{}
	engine := &chat.Engine{
		Model:   &scriptReply{},
		Name:    "gemini-3-flash-preview",
		Tools:   tools,
		Prompts: okPrompt{},
		Log:     zerolog.Nop(),
	}
	mux := http.NewServeMux()
	Register(mux, Options{Chat: engine, ChatModel: "gemini-3-flash-preview"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"messages":[{"role":"user","text":"what does web-0 depend on?"}]}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "get_dependencies") || !strings.Contains(rec.Body.String(), "event: text") || !strings.Contains(rec.Body.String(), "event: done") {
		t.Fatalf("sse %s", rec.Body.String())
	}
	if tools.name != "get_dependencies" {
		t.Fatalf("tool %s", tools.name)
	}
}

func TestVoiceProxiesWithoutExposingTheKey(t *testing.T) {
	live := &fakeLive{msg: make(chan *genai.LiveServerMessage, 2), text: make(chan string, 1)}
	live.msg <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn:    &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{1, 2, 3, 4}}}}},
		TurnComplete: true,
	}}
	close(live.msg)
	mux := http.NewServeMux()
	Register(mux, Options{
		Chat:       &chat.Engine{Prompts: okPrompt{}, Tools: &recordTools{}, Model: &scriptReply{}, Log: zerolog.Nop()},
		Live:       func(context.Context, *genai.LiveConnectConfig) (LiveSession, error) { return live, nil },
		VoiceModel: "gemini-3.8-live",
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/voice"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if resp != nil {
		body, _ := io.ReadAll(resp.Body)
		if strings.Contains(string(body), "api") && strings.Contains(strings.ToLower(string(body)), "key") {
			t.Fatalf("handshake body %s", body)
		}
	}
	_, data, err := conn.ReadMessage()
	if err != nil || !strings.Contains(string(data), `"ready"`) || strings.Contains(string(data), "AIza") {
		t.Fatalf("ready %s err=%v", data, err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"text","text":"say ready"}`)); err != nil {
		t.Fatal(err)
	}
	kind, payload, err := conn.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || len(payload) != 4 {
		t.Fatalf("audio kind %d len %d err %v", kind, len(payload), err)
	}
	select {
	case got := <-live.text:
		if got != "say ready" {
			t.Fatalf("text %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("voice text was not forwarded")
	}
}

func TestVoiceRejectsAForeignOrigin(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, Options{
		Chat: &chat.Engine{Prompts: okPrompt{}, Tools: &recordTools{}, Model: &scriptReply{}, Log: zerolog.Nop()},
		Live: func(context.Context, *genai.LiveConnectConfig) (LiveSession, error) {
			return nil, errors.New("should not dial")
		},
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/voice", http.Header{"Origin": []string{"http://evil.example"}})
	if err == nil {
		t.Fatal("foreign origin was accepted")
	}
	if resp != nil && resp.StatusCode == http.StatusSwitchingProtocols {
		t.Fatal("upgraded")
	}
}

type okPrompt struct{}

func (okPrompt) Load(context.Context) (prompt.Loaded, error) {
	return prompt.Loaded{Status: prompt.StatusOK, Text: "version: p10-1\nok", Version: "p10-1", Hash: "abc"}, nil
}

type scriptReply struct{ n int }

func (m *scriptReply) Generate(context.Context, gemini.GenerateRequest) (gemini.GenerateResult, error) {
	m.n++
	if m.n == 1 {
		return gemini.GenerateResult{Calls: []gemini.FunctionCall{{ID: "c1", Name: "get_dependencies", Args: map[string]any{"name": "web-0", "direction": "down", "depth": float64(1)}}}}, nil
	}
	return gemini.GenerateResult{Text: "web-0 depends on `payments`.", ReportedModel: "models/gemini-3-flash-preview"}, nil
}

type captureTools struct{ args map[string]any }

func (c *captureTools) Call(_ context.Context, _ string, args map[string]any) (map[string]any, error) {
	c.args = args
	return map[string]any{"issues": []any{}, "total": 0}, nil
}

type recordTools struct{ name string }

func (r *recordTools) Call(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
	r.name = name
	return map[string]any{"service": "web-0", "downstream": []any{map[string]any{"name": "payments"}}}, nil
}

type fakeLive struct {
	msg  chan *genai.LiveServerMessage
	text chan string
}

func (f *fakeLive) SendRealtimeInput(in genai.LiveRealtimeInput) error {
	if in.Text != "" {
		f.text <- in.Text
	}
	return nil
}
func (f *fakeLive) SendToolResponse(genai.LiveToolResponseInput) error { return nil }
func (f *fakeLive) Receive() (*genai.LiveServerMessage, error) {
	msg, ok := <-f.msg
	if !ok {
		return nil, errors.New("closed")
	}
	return msg, nil
}
func (f *fakeLive) Close() error { return nil }
