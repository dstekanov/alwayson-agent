//go:build live

package usage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
)

func TestLiveProviderUsageReconcile(t *testing.T) {
	key := loadKey(t)
	log := zerolog.New(os.Stderr)
	client, err := gemini.New(key, log)
	if err != nil {
		t.Fatal(err)
	}
	tr := New(Config{Namespace: "alwayson-learn", Workspace: "provider-reconcile", Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-decision-1", ComponentDecision, 64)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	choice, err := client.Decide(ctx, `{"service":"web-0","reason":"BackOff","note":"synthetic lab reconcile"}`)
	if err != nil {
		tr.Finish(lease, Actual{Err: true, Latency: time.Second})
		t.Fatal(err)
	}
	act := Actual{ProviderModel: choice.Model, Latency: time.Second}
	if choice.InputTokens != nil && choice.OutputTokens != nil {
		in := int64(*choice.InputTokens)
		out := int64(*choice.OutputTokens)
		think := int64(0)
		act.Input, act.Output, act.Thinking = &in, &out, &think
	}
	tr.Finish(lease, act)
	snap := tr.Snapshot()
	model := snap.Models[0]
	t.Logf("decision model=%s input=%v output=%v requests=%d errors=%d cost_status=%s cost=%v", choice.Model, choice.InputTokens, choice.OutputTokens, model.Requests, model.Errors, model.CostStatus, model.CostUSD)
	if model.Requests != 1 || model.Errors != 0 {
		t.Fatalf("counts = %+v", model)
	}
	if choice.InputTokens == nil || int64(*choice.InputTokens) != model.Input {
		t.Fatalf("input provider=%v tracker=%d", choice.InputTokens, model.Input)
	}
	if choice.OutputTokens == nil || int64(*choice.OutputTokens) != model.Output {
		t.Fatalf("output provider=%v tracker=%d", choice.OutputTokens, model.Output)
	}
	if model.Output == 0 && model.Thinking == 0 {
		if model.CostStatus != "estimated" || model.CostUSD == nil {
			t.Fatalf("expected an input estimate, got %+v", model)
		}
		want := float64(model.Input) / 1e6 * 0.10
		if *model.CostUSD != want {
			t.Fatalf("estimate %v want %v", *model.CostUSD, want)
		}
	}
	gen, err := gemini.NewGenerator(key, log)
	if err != nil {
		t.Fatal(err)
	}
	lease, err = tr.Begin("gemini-3-flash-preview", ComponentChat, 128)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	resp, err := gen.Generate(ctx, gemini.GenerateRequest{
		Model: "gemini-3-flash-preview", MaxOutputTokens: 64,
		Turns: []gemini.Turn{{Role: "user", Text: "Reply with the single word ready."}},
	})
	if err != nil {
		tr.Finish(lease, Actual{Err: true, Latency: time.Since(started)})
		t.Fatal(err)
	}
	chat := Actual{ProviderModel: resp.ReportedModel, Latency: time.Since(started)}
	if resp.SplitKnown {
		in := int64(resp.InputTokens)
		out := int64(resp.CandidateTokens)
		think := int64(resp.ThinkingTokens)
		chat.Input, chat.Output, chat.Thinking = &in, &out, &think
	} else if resp.UsageKnown {
		total := int64(resp.InputTokens + resp.OutputTokens)
		chat.Unsplit = &total
	}
	tr.Finish(lease, chat)
	var chatSnap ModelSnap
	for _, item := range tr.Snapshot().Models {
		if item.Model == "gemini-3-flash-preview" {
			chatSnap = item
		}
	}
	t.Logf("chat reported=%s input=%d candidates=%d thinking=%d split=%v requests=%d cost_status=%s", resp.ReportedModel, resp.InputTokens, resp.CandidateTokens, resp.ThinkingTokens, resp.SplitKnown, chatSnap.Requests, chatSnap.CostStatus)
	if chatSnap.Requests != 1 {
		t.Fatalf("chat snapshot = %+v", chatSnap)
	}
	if resp.SplitKnown && (chatSnap.Input != int64(resp.InputTokens) || chatSnap.Output != int64(resp.CandidateTokens) || chatSnap.Thinking != int64(resp.ThinkingTokens)) {
		t.Fatalf("chat tokens were not copied once: %+v", chatSnap)
	}
	if chatSnap.CostStatus != "unknown" || chatSnap.CostUSD != nil {
		t.Fatalf("chat price is not in the table and must stay unknown: %+v", chatSnap)
	}
}

func loadKey(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range splitLines(string(raw)) {
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		name, value, ok := cutEnv(line)
		if ok && name == "GEMINI_API_KEY" && os.Getenv(name) == "" {
			t.Setenv(name, value)
		}
	}
	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		t.Fatal("GEMINI_API_KEY is empty")
	}
	return key
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, trim(s[start:i]))
			start = i + 1
		}
	}
	return append(out, trim(s[start:]))
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func cutEnv(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return trim(s[:i]), trimQuotes(trim(s[i+1:])), true
		}
	}
	return "", "", false
}

func trimQuotes(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
