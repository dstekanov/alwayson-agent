//go:build live

package chat

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/mcp/server"
	"github.com/dstekanov/alwayson-learn/internal/prompt"
	"github.com/dstekanov/alwayson-learn/internal/version"
)

func TestLiveDependencyQuestion(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if key == "" {
		t.Fatal("GEMINI_API_KEY is not set")
	}
	raw, err := os.ReadFile("../../docs/chat-system-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	if _, ok := prompt.MatchChat(text); !ok {
		t.Fatal("chat prompt file is not the registry entry")
	}
	nodes, err := catalog.LoadFile("../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	store := catalog.NewStore()
	store.Replace(catalog.Snapshot{Source: "file", Map: "catalog", Nodes: nodes})
	tools := server.New("127.0.0.1:0", version.Current(), zerolog.Nop(), server.Sources{Catalog: store})
	loader := prompt.New(prompt.Options{
		Store: approvedNote{text: text},
		Map:   "session",
		Key:   prompt.ChatKey,
		TTL:   time.Minute,
		Match: prompt.MatchChat,
		Log:   zerolog.Nop(),
	})
	gen, err := gemini.NewGenerator(key, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	engine := &Engine{
		Model: gen.WithComponent("gemini-chat"), Name: "gemini-3-flash-preview",
		Tools: tools, Prompts: loader, Log: zerolog.New(os.Stderr),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var events []Event
	err = engine.Run(ctx, []Message{{Role: "user", Text: "What does web-0 depend on? Use the dependency tool."}}, func(ev Event) error {
		events = append(events, ev)
		if ev.Type == "tool" {
			t.Logf("tool %s args=%v", ev.Tool, ev.Args)
		}
		if ev.Type == "text" {
			t.Logf("text %s", ev.Text)
		}
		if ev.Type == "done" {
			t.Logf("done model=%s input=%d output=%d", ev.Model, ev.InputTokens, ev.OutputTokens)
		}
		if ev.Type == "error" {
			t.Logf("error %s", ev.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var tool string
	var answer string
	for _, ev := range events {
		if ev.Type == "tool" {
			tool = ev.Tool
		}
		if ev.Type == "text" {
			answer += ev.Text
		}
		if ev.Type == "error" {
			t.Fatalf("chat error %s", ev.Text)
		}
	}
	if tool != "get_dependencies" && tool != "get_services" {
		t.Fatalf("tool trace = %q events=%+v", tool, events)
	}
	if !strings.Contains(strings.ToLower(answer), "payments") {
		t.Fatalf("answer %q", answer)
	}
}

type approvedNote struct{ text string }

func (a approvedNote) FindPromptNotes(context.Context, string) ([]prompt.Note, bool, error) {
	return []prompt.Note{{
		QN:   "session//memory/chat-system-prompt",
		Text: a.text,
		Attrs: map[string]string{
			"type": "prompt", "workspace": "global", "memory_key": "prompt:chat-system-prompt",
		},
	}}, false, nil
}

func (approvedNote) RememberPrompt(context.Context, string, string, map[string]string) (string, error) {
	return "", errors.New("live chat test does not seed")
}
