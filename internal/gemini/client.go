// Package gemini calls gemini-decision-1 through the Decisions API.
//
// The client is the interactions client inside google.golang.org/genai v1.79.1.
// genai.NewClient is not used. That constructor reads process environment
// variables and can select Vertex application-default credentials.
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/genai/interactions"
	"google.golang.org/genai/interactions/models/components"
	"google.golang.org/genai/interactions/models/decisions"
	"google.golang.org/genai/interactions/models/operations"
	"google.golang.org/genai/interactions/retry"
)

const (
	// ModelID is the only decision model this process calls.
	ModelID = "gemini-decision-1"
	// ModelName is the Decisions API model resource name.
	ModelName = "models/" + ModelID
	// DeveloperBaseURL is the Gemini Developer API origin.
	DeveloperBaseURL = "https://generativelanguage.googleapis.com/"
	// APIVersion is the version the Decisions API documents for this model.
	APIVersion = "v1beta"

	decisionInstructions = "Score the operational impact of this issue on users and the business as info, warning, or critical. Use only the supplied events, service graph, context, and history."
	maxResponseBytes     = 1 << 20
)

var (
	// ErrDisabled is returned when Decide is called without a client.
	ErrDisabled = errors.New("gemini client is disabled")
	// ErrInvalidChoice means the response did not select info, warning, or critical.
	ErrInvalidChoice = errors.New("invalid decision choice")
	// ErrInvalidProbability means the selected option's probability was absent or out of range.
	ErrInvalidProbability = errors.New("invalid decision probability")
	// ErrInvalidConfidence means provider confidence was absent or out of range.
	ErrInvalidConfidence = errors.New("invalid decision confidence")
	// ErrInconsistent remains for a caller that wants to compare the two scores.
	// Decide does not return it. The API defines confidence as the top outcome's
	// probability, and it does not require the client to reject a response when
	// the encoded numbers differ.
	ErrInconsistent = errors.New("decision confidence does not match the selected probability")

	errRedirect = errors.New("gemini redirect refused")
)

// Choice is a validated severity selection.
// Probability is the probability of the selected option.
// Confidence is the provider's confidence that the top outcome is right.
// A nil pointer means the response omitted that value.
type Choice struct {
	Severity     string
	Probability  *float64
	Confidence   *float64
	Model        string
	InputTokens  *int
	OutputTokens *int
	TotalTokens  *int
}

// Client calls the Decisions API once per Decide.
type Client struct {
	sdk   *interactions.GenAI
	key   string
	tee   *bodyTee
	log   zerolog.Logger
	model string
}

// New builds a client that only calls the Gemini Developer API.
// An empty key is refused. The key is not written to the logger.
func New(key string, log zerolog.Logger) (*Client, error) {
	return newClient(key, DeveloperBaseURL, false, nil, log)
}

// NewLoopback builds a client whose requests stay on an HTTP loopback URL.
// Tests use it with an httptest server. Redirects are still refused.
func NewLoopback(key, baseURL string, httpClient *http.Client, log zerolog.Logger) (*Client, error) {
	if httpClient == nil {
		return nil, errors.New("gemini loopback client requires an HTTP client")
	}
	return newClient(key, baseURL, true, httpClient, log)
}

func newClient(key, baseURL string, loopback bool, httpClient *http.Client, log zerolog.Logger) (*Client, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, errors.New("gemini auth apikey requires an API key")
	}
	baseURL = strings.TrimSpace(baseURL)
	if loopback {
		if err := validateLoopback(baseURL); err != nil {
			return nil, err
		}
	} else if baseURL != DeveloperBaseURL {
		return nil, fmt.Errorf("gemini endpoint %q is refused", baseURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	base := httpClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	tee := &bodyTee{next: base}
	pinned := &http.Client{
		Transport: &pinnedTransport{next: tee, loopback: loopback},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errRedirect
		},
		Timeout: httpClient.Timeout,
	}
	sdk := interactions.New(
		interactions.WithSecurity(components.Security{APIKey: &key}),
		interactions.WithClient(pinned),
		interactions.WithServerURL(baseURL),
		interactions.WithAPIVersion(APIVersion),
		interactions.WithRetryConfig(noRetry()),
	)
	return &Client{
		sdk:   sdk,
		key:   key,
		tee:   tee,
		log:   log.With().Str("component", "gemini").Logger(),
		model: ModelName,
	}, nil
}

func noRetry() retry.Config {
	zero := 0
	return retry.Config{Strategy: "none", MaxRetries: &zero, RetryConnectionErrors: false}
}

// Decide posts one choice question. It does not retry and it does not log the input.
func (c *Client) Decide(ctx context.Context, input string) (Choice, error) {
	if c == nil || c.sdk == nil {
		return Choice{}, ErrDisabled
	}
	if strings.TrimSpace(input) == "" {
		return Choice{}, errors.New("decide: input is required")
	}
	c.tee.clear()
	req := operations.CreateDecisionRequest{
		Body: decisions.CreateDecisionRequest{
			Input: decisions.NewInput(input),
			Model: c.model,
			Questions: map[string]decisions.Question{
				"severity": decisions.NewQuestion(decisions.ChoiceQuestion{
					Criteria: map[string]string{
						"info":     "No material user or business impact; informational only.",
						"warning":  "Degraded service or limited user impact that needs attention.",
						"critical": "Severe user or business impact; immediate attention required.",
					},
					Instructions: decisions.NewChoiceQuestionInstructions(decisionInstructions),
				}),
			},
		},
	}
	started := time.Now()
	_, err := c.sdk.Decisions.Create(ctx, req, operations.WithRetries(noRetry()))
	latency := time.Since(started)
	raw := c.tee.snapshot()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			c.log.Warn().Str("method", "decisions").Str("model", c.model).Dur("latency", latency).Msg("decisions timeout")
			return Choice{}, context.DeadlineExceeded
		}
		if errors.Is(err, context.Canceled) {
			c.log.Warn().Str("method", "decisions").Str("model", c.model).Dur("latency", latency).Msg("decisions cancelled")
			return Choice{}, context.Canceled
		}
		c.log.Warn().Str("method", "decisions").Str("model", c.model).Dur("latency", latency).Msg("decisions failed")
		return Choice{}, redact(err, c.key)
	}
	choice, err := parseChoice(raw)
	if err != nil {
		c.logResponseScores(raw, latency)
		c.log.Warn().Str("method", "decisions").Str("model", c.model).Dur("latency", latency).Msg("decisions rejected")
		return Choice{}, err
	}
	choice.Model = c.model
	ev := c.log.Info().Str("method", "decisions").Str("model", c.model).Dur("latency", latency)
	if choice.InputTokens != nil {
		ev = ev.Int("inputTokens", *choice.InputTokens)
	}
	if choice.OutputTokens != nil {
		ev = ev.Int("outputTokens", *choice.OutputTokens)
	}
	ev.Msg("decisions")
	return choice, nil
}

func (c *Client) logResponseScores(raw []byte, latency time.Duration) {
	var body struct {
		Answers map[string]struct {
			Type          string             `json:"type"`
			Choice        string             `json:"choice"`
			Confidence    *float64           `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			Input  *int `json:"total_input_tokens"`
			Output *int `json:"total_output_tokens"`
			Total  *int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return
	}
	ans, ok := body.Answers["severity"]
	if !ok {
		return
	}
	ev := c.log.Info().Str("method", "decisions").Str("model", c.model).Dur("latency", latency).Str("answerType", ans.Type).Str("choice", ans.Choice)
	if ans.Confidence != nil {
		ev = ev.Float64("confidence", *ans.Confidence)
	}
	for _, key := range []string{"info", "warning", "critical"} {
		if value, exists := ans.Probabilities[key]; exists {
			ev = ev.Float64("p_"+key, value)
		}
	}
	if body.Usage.Input != nil {
		ev = ev.Int("inputTokens", *body.Usage.Input)
	}
	if body.Usage.Output != nil {
		ev = ev.Int("outputTokens", *body.Usage.Output)
	}
	if body.Usage.Total != nil {
		ev = ev.Int("totalTokens", *body.Usage.Total)
	}
	ev.Msg("decisions response")
}

func redact(err error, key string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if key != "" {
		msg = strings.ReplaceAll(msg, key, "[redacted]")
	}
	return errors.New(msg)
}

func validateLoopback(baseURL string) error {
	if !strings.HasPrefix(baseURL, "http://127.0.0.1:") && !strings.HasPrefix(baseURL, "http://[::1]:") {
		return fmt.Errorf("gemini test endpoint %q is refused", baseURL)
	}
	if strings.Contains(baseURL, "@") {
		return fmt.Errorf("gemini test endpoint %q is refused", baseURL)
	}
	return nil
}

type bodyTee struct {
	next http.RoundTripper
	mu   sync.Mutex
	last []byte
}

func (b *bodyTee) clear() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.last = nil
	b.mu.Unlock()
}

func (b *bodyTee) snapshot() []byte {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.last...)
}

func (b *bodyTee) RoundTrip(req *http.Request) (*http.Response, error) {
	next := b.next
	if next == nil {
		next = http.DefaultTransport
	}
	res, err := next.RoundTrip(req)
	if err != nil || res == nil || res.Body == nil {
		return res, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	_ = res.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	b.mu.Lock()
	b.last = append([]byte(nil), raw...)
	b.mu.Unlock()
	res.Body = io.NopCloser(bytes.NewReader(raw))
	return res, nil
}

type pinnedTransport struct {
	next     http.RoundTripper
	loopback bool
}

func (p *pinnedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("gemini request is missing a URL")
	}
	if req.URL.User != nil {
		return nil, errors.New("gemini URL userinfo is refused")
	}
	host := req.URL.Hostname()
	if p.loopback {
		if req.URL.Scheme != "http" || (host != "127.0.0.1" && host != "::1") {
			return nil, fmt.Errorf("gemini test endpoint %s is refused", req.URL.Host)
		}
	} else if req.URL.Scheme != "https" || host != "generativelanguage.googleapis.com" {
		return nil, fmt.Errorf("gemini endpoint %s is refused", req.URL.Host)
	}
	next := p.next
	if next == nil {
		next = http.DefaultTransport
	}
	return next.RoundTrip(req)
}
