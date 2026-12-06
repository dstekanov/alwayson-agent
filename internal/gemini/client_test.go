package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestDecidePostsOneChoiceAndKeepsProbabilityApartFromConfidence(t *testing.T) {
	var hits []string
	var body map[string]any
	var header string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Method+" "+r.URL.Path)
		header = r.Header.Get("x-goog-api-key")
		if strings.Contains(r.URL.Path, "generateContent") {
			t.Errorf("decision call hit generateContent: %s", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {"severity": {
				"type": "choice",
				"choice": "warning",
				"confidence": 0.81,
				"probabilities": {"info": 0.05, "warning": 0.81, "critical": 0.14}
			}},
			"usage": {"total_tokens": 12, "total_input_tokens": 12, "total_output_tokens": 0}
		}`))
	}))
	t.Cleanup(hs.Close)

	var log bytes.Buffer
	c, err := NewLoopback("test-key", hs.URL, hs.Client(), zerolog.New(&log))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Decide(context.Background(), `{"issue_generation":1,"service":{"name":"web-0"}}`)
	if err != nil {
		t.Fatalf("Decide: %v hits=%v", err, hits)
	}
	if len(hits) != 1 || hits[0] != "POST /v1beta/decisions" {
		t.Fatalf("hits = %v", hits)
	}
	if header != "test-key" {
		t.Fatalf("api key header = %q", header)
	}
	if body["model"] != ModelName {
		t.Fatalf("model = %v", body["model"])
	}
	qs := body["questions"].(map[string]any)
	sev := qs["severity"].(map[string]any)
	if sev["type"] != "choice" {
		t.Fatalf("question = %v", sev)
	}
	if got.Severity != "warning" || got.Probability == nil || *got.Probability != 0.81 || got.Confidence == nil || *got.Confidence != 0.81 {
		t.Fatalf("choice = %+v", got)
	}
	if got.Probability == got.Confidence {
		t.Fatal("probability and confidence share storage")
	}
	if got.InputTokens == nil || *got.InputTokens != 12 || got.OutputTokens == nil || *got.OutputTokens != 0 {
		t.Fatalf("usage = %+v", got)
	}
	if strings.Contains(log.String(), "test-key") || strings.Contains(log.String(), "web-0") {
		t.Fatalf("log leaked key or payload: %s", log.String())
	}
}

func TestMissingUsageStaysMissingAndRetriesStayOff(t *testing.T) {
	hits := 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"unavailable"}}`))
	}))
	t.Cleanup(hs.Close)
	c, err := NewLoopback("test-key", hs.URL, hs.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decide(context.Background(), "input"); err == nil {
		t.Fatal("expected transport error")
	}
	if hits != 1 {
		t.Fatalf("requests = %d, want 1", hits)
	}

	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {"severity": {
				"type": "choice",
				"choice": "info",
				"confidence": 0.5,
				"probabilities": {"critical": 0.25, "info": 0.5, "warning": 0.25}
			}}
		}`))
	}))
	t.Cleanup(ok.Close)
	c, err = NewLoopback("test-key", ok.URL, ok.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Decide(context.Background(), "input")
	if err != nil {
		t.Fatal(err)
	}
	if got.InputTokens != nil || got.OutputTokens != nil || got.TotalTokens != nil {
		t.Fatalf("missing usage was invented: %+v", got)
	}
	if got.Probability == nil || got.Confidence == nil || *got.Probability != 0.5 || *got.Confidence != 0.5 {
		t.Fatalf("choice = %+v", got)
	}
}

func TestMalformedChoiceDoesNotFillZeroScores(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{name: "alias", body: choiceJSON("warn", 0.9, `{"info":0.05,"warning":0.9,"critical":0.05}`), want: ErrInvalidChoice},
		{name: "missing probability", body: `{"answers":{"severity":{"type":"choice","choice":"warning","confidence":0.81}}}`, want: ErrInvalidProbability},
		{name: "missing confidence", body: `{"answers":{"severity":{"type":"choice","choice":"warning","probabilities":{"info":0.05,"warning":0.81,"critical":0.14}}}}`, want: ErrInvalidConfidence},
		{name: "not the winner", body: choiceJSON("info", 0.05, `{"info":0.05,"warning":0.81,"critical":0.14}`), want: ErrInvalidChoice},
		{name: "score question", body: `{"answers":{"severity":{"type":"score","score":1}}}`, want: ErrInvalidChoice},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseChoice([]byte(tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want.Error()) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got.Probability != nil || got.Confidence != nil || got.Severity != "" {
				t.Fatalf("partial choice = %+v", got)
			}
		})
	}
}

func TestRedirectAndForeignHostAreRefused(t *testing.T) {
	var hits int
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "http://127.0.0.1:1/gone", http.StatusFound)
	}))
	t.Cleanup(hs.Close)
	c, err := NewLoopback("test-key", hs.URL, hs.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decide(context.Background(), "input"); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect err = %v", err)
	}
	if hits != 1 {
		t.Fatalf("requests = %d", hits)
	}

	pin := &pinnedTransport{next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("foreign host was dialed")
		return nil, nil
	})}
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v1beta/decisions", nil)
	if _, err := pin.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("foreign host err = %v", err)
	}
	req, _ = http.NewRequest(http.MethodPost, "http://generativelanguage.googleapis.com/v1beta/decisions", nil)
	if _, err := pin.RoundTrip(req); err == nil {
		t.Fatal("plain HTTP developer host was accepted")
	}
}

func TestEnvironmentDoesNotSelectTheEndpointOrTheKey(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "env-secret-key")
	t.Setenv("GOOGLE_API_KEY", "env-secret-key")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "true")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "env-project")
	var gotKey, gotHost string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-goog-api-key")
		gotHost = r.Host
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {"severity": {
				"type": "choice", "choice": "critical", "confidence": 0.7,
				"probabilities": {"critical": 0.7, "info": 0.1, "warning": 0.2}
			}}
		}`))
	}))
	t.Cleanup(hs.Close)
	c, err := NewLoopback("test-key", hs.URL, hs.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decide(context.Background(), "input"); err != nil {
		t.Fatal(err)
	}
	if gotKey != "test-key" || strings.Contains(gotKey, "env-secret") {
		t.Fatalf("key header = %q", gotKey)
	}
	if gotHost == "" || strings.Contains(gotHost, "generativelanguage") {
		t.Fatalf("host = %q", gotHost)
	}
	if _, err := New("", zerolog.Nop()); err == nil {
		t.Fatal("empty key was accepted")
	}
	if os.Getenv("GEMINI_API_KEY") != "env-secret-key" {
		t.Fatal("test disturbed the environment")
	}
}

func TestConfidenceStaysSeparateWhenItDiffersFromSelectedProbability(t *testing.T) {
	got, err := parseChoice([]byte(choiceJSON("warning", 0.2, `{"info":0.05,"warning":0.81,"critical":0.14}`)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Probability == nil || *got.Probability != 0.81 || got.Confidence == nil || *got.Confidence != 0.2 {
		t.Fatalf("choice = %+v", got)
	}
	if got.Probability == got.Confidence {
		t.Fatal("probability and confidence share storage")
	}
}

func TestAlphabeticalTieUsesTheFirstChoice(t *testing.T) {
	raw := []byte(`{"answers":{"severity":{"type":"choice","choice":"info","confidence":0.4,"probabilities":{"critical":0.2,"info":0.4,"warning":0.4}}}}`)
	got, err := parseChoice(raw)
	if err != nil || got.Severity != "info" || got.Probability == nil || *got.Probability != 0.4 {
		t.Fatalf("tie = %+v err=%v", got, err)
	}
	raw = []byte(`{"answers":{"severity":{"type":"choice","choice":"warning","confidence":0.4,"probabilities":{"critical":0.2,"info":0.4,"warning":0.4}}}}`)
	if _, err := parseChoice(raw); err == nil {
		t.Fatal("tied warning was accepted ahead of info")
	}
}

func TestDeadlineIsOneAttempt(t *testing.T) {
	var hits atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(hs.Close)
	c, err := NewLoopback("test-key", hs.URL, hs.Client(), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = c.Decide(ctx, "input")
	if err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("err = %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func choiceJSON(choice string, confidence float64, probs string) string {
	return `{"answers":{"severity":{"type":"choice","choice":"` + choice + `","confidence":` + jsonNumber(confidence) + `,"probabilities":` + probs + `}}}`
}

func jsonNumber(v float64) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
