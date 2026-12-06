package gemini

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"google.golang.org/genai"
)

func TestGenerateContentPinsTheRequestAndDoesNotContinue(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "env-secret-key")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "http://127.0.0.1:9")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "true")
	t.Setenv("GOOGLE_GENAI_API_VERSION", "v1")
	var hits atomic.Int32
	var gotPath, gotKey, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-goog-api-key")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"CONTINUATION","continuationToken":"YQ=="}],
			"usageMetadata":{"promptTokenCount":11,"toolUsePromptTokenCount":7,"candidatesTokenCount":3,"thoughtsTokenCount":2,"totalTokenCount":23},
			"modelVersion":"models/gemini-3.8-flash"
		}`))
	}))
	t.Cleanup(srv.Close)
	gen, err := NewGeneratorLoopback("test-key", srv.URL+"/", srv.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	out, err := gen.Generate(context.Background(), GenerateRequest{
		Model:           GenerateModel,
		MaxOutputTokens: 128,
		ThinkingBudget:  1024,
		Turns:           []Turn{{Role: "user", Text: "review"}},
		Tools:           []Tool{{Name: "submit_reflection", Description: "finish", Schema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d path=%s", hits.Load(), gotPath)
	}
	if !strings.Contains(gotPath, "/v1beta/") || !strings.Contains(gotPath, "generateContent") || strings.Contains(gotPath, "decisions") {
		t.Fatalf("path = %s", gotPath)
	}
	if gotKey != "test-key" {
		t.Fatal("request key was not the explicit test key")
	}
	if strings.Contains(gotBody, "env-secret-key") || strings.Contains(gotPath, "env-secret-key") {
		t.Fatal("request contains the environment key")
	}
	if !strings.Contains(gotPath, GenerateModel) {
		t.Fatalf("path = %s", gotPath)
	}
	if strings.Contains(gotBody, "maxOutputTokens") || strings.Contains(gotBody, "thinkingBudget") || strings.Contains(gotBody, "thinkingConfig") {
		t.Fatalf("body set an output or thinking cap: %s", gotBody)
	}
	// v1.79.1 keeps AutomaticContinuation in the client. A nil flag would send
	// another request when finishReason is CONTINUATION. One request is the proof.
	if out.InputTokens != 18 || out.OutputTokens != 5 || out.CandidateTokens != 3 || out.ThinkingTokens != 2 || !out.SplitKnown || out.ReportedModel != "models/gemini-3.8-flash" {
		t.Fatalf("usage = %+v", out)
	}
}

func TestThoughtSignatureIsEchoedOnTheNextTurn(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
	}))
	t.Cleanup(srv.Close)
	gen, err := NewGeneratorLoopback("test-key", srv.URL+"/", srv.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	_, err = gen.Generate(context.Background(), GenerateRequest{
		Model:           GenerateModel,
		MaxOutputTokens: 64,
		Turns: []Turn{{
			Role: "model",
			Raw: &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{{
				FunctionCall:     &genai.FunctionCall{Name: "get_issues"},
				ThoughtSignature: []byte{1, 2, 3, 4},
			}}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotBody, "thoughtSignature") || !strings.Contains(gotBody, "get_issues") {
		t.Fatalf("thought signature was not echoed: %s", gotBody)
	}
}

func TestSDKRetryStaysOneAttempt(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":500,"message":"nope","status":"INTERNAL"}}`))
	}))
	t.Cleanup(srv.Close)
	gen, err := NewGeneratorLoopback("test-key", srv.URL+"/", srv.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	_, err = gen.Generate(context.Background(), GenerateRequest{Model: GenerateModel, Turns: []Turn{{Role: "user", Text: "review"}}})
	if err == nil {
		t.Fatal("expected an error")
	}
	if _, ok := err.(*TransientError); ok {
		t.Fatal("500 was classified as transient")
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func TestGatewayTimeoutIsTransientAndNotRetriedByTheSDK(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error":{"code":504,"message":"timeout","status":"DEADLINE_EXCEEDED"}}`))
	}))
	t.Cleanup(srv.Close)
	gen, err := NewGeneratorLoopback("test-key", srv.URL+"/", srv.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	_, err = gen.Generate(context.Background(), GenerateRequest{Model: GenerateModel, Turns: []Turn{{Role: "user", Text: "review"}}})
	var transient *TransientError
	if !errorsAs(err, &transient) || transient.HTTPStatus() != 504 || hits.Load() != 1 {
		t.Fatalf("err=%v hits=%d", err, hits.Load())
	}
}

func errorsAs(err error, target **TransientError) bool {
	if err == nil {
		return false
	}
	got, ok := err.(*TransientError)
	if !ok {
		return false
	}
	*target = got
	return true
}
