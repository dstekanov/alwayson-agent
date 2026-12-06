package gemini

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/genai"
)

// GenerateModel is the explicit reflection model. The process does not
// discover a substitute when this name is rejected.
const GenerateModel = "gemini-3.8-flash"

// TransientError is an HTTP 429, 503, or 504 from one GenerateContent call.
// The SDK was configured for a single attempt. A second attempt is the
// caller's decision and is not performed here.
type TransientError struct {
	Code    int
	Status  string
	Message string
}

func (e *TransientError) Error() string {
	if e == nil {
		return "transient model error"
	}
	if e.Message == "" {
		return fmt.Sprintf("transient model error %d", e.Code)
	}
	return fmt.Sprintf("transient model error %d: %s", e.Code, e.Message)
}

// HTTPStatus reports the status that the reflection loop may retry once.
func (e *TransientError) HTTPStatus() int {
	if e == nil {
		return 0
	}
	return e.Code
}

// Turn is one conversation item sent to GenerateContent.
// Role is user, model, or tool. Tool results are data for the model.
type Turn struct {
	Role    string
	Text    string
	Calls   []FunctionCall
	Results []FunctionResult
	// Raw is the provider content for a model turn. It is sent back unchanged
	// so thought signatures on function-call parts survive the next request.
	Raw *genai.Content
}

// FunctionCall is one model tool call.
type FunctionCall struct {
	ID   string
	Name string
	Args map[string]any
}

// FunctionResult is one tool result handed back as data.
type FunctionResult struct {
	ID       string
	Name     string
	Response map[string]any
}

// Tool is one function declaration.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

// GenerateRequest is one model turn. Model is sent unchanged.
type GenerateRequest struct {
	Model           string
	System          string
	Turns           []Turn
	Tools           []Tool
	ForceTool       string
	MaxOutputTokens int32
	ThinkingBudget  int32
}

// GenerateResult is the model turn. ReportedModel is the response model
// version when the provider sends one. The caller keeps requesting Model.
type GenerateResult struct {
	ReportedModel   string
	Text            string
	Calls           []FunctionCall
	InputTokens     int
	OutputTokens    int
	CandidateTokens int
	ThinkingTokens  int
	SplitKnown      bool
	UsageKnown      bool
	Raw             *genai.Content
}

// Generator calls Models.GenerateContent. It does not call the Decisions API.
type Generator struct {
	sdk  *genai.Client
	base zerolog.Logger
	log  zerolog.Logger
}

// NewGenerator pins the Gemini Developer API. The key is the caller's.
// genai.NewClient still consults the process environment. Explicit backend,
// key, base URL, and API version take precedence over those variables.
func NewGenerator(key string, log zerolog.Logger) (*Generator, error) {
	return newGenerator(key, DeveloperBaseURL, false, nil, log)
}

// NewGeneratorLoopback is the test constructor. Redirects are refused and
// only an http loopback base URL is accepted.
func NewGeneratorLoopback(key, baseURL string, httpClient *http.Client, log zerolog.Logger) (*Generator, error) {
	if httpClient == nil {
		return nil, errors.New("gemini loopback client requires an HTTP client")
	}
	return newGenerator(key, baseURL, true, httpClient, log)
}

func newGenerator(key, baseURL string, loopback bool, httpClient *http.Client, log zerolog.Logger) (*Generator, error) {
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
	pinned := &http.Client{
		Transport: &pinnedTransport{next: base, loopback: loopback},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errRedirect
		},
		Timeout: httpClient.Timeout,
	}
	// v1.79.1 retryHTTPRequest: a nil RetryOptions performs one attempt, and
	// Attempts of 0 or 1 also performs one attempt. The value is set so a
	// later default cannot become five attempts.
	// shouldEnableAutomaticContinuation returns true when the request flag is
	// nil. Each Generate call sets the flag false so a continuation token
	// does not send another billed request.
	one := int32(1)
	sdk, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		Backend:    genai.BackendGeminiAPI,
		APIKey:     key,
		HTTPClient: pinned,
		HTTPOptions: genai.HTTPOptions{
			BaseURL:    baseURL,
			APIVersion: APIVersion,
			RetryOptions: &genai.HTTPRetryOptions{
				Attempts: &one,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	return &Generator{sdk: sdk, base: log, log: log.With().Str("component", "gemini-reflection").Logger()}, nil
}

// WithComponent returns a client that logs under name. The HTTP client is shared.
func (g *Generator) WithComponent(name string) *Generator {
	if g == nil {
		return nil
	}
	cp := *g
	cp.log = g.base.With().Str("component", strings.TrimSpace(name)).Logger()
	return &cp
}

// ConnectLive opens one Gemini Live session. The API key stays in this process.
func (g *Generator) ConnectLive(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (*genai.Session, error) {
	if g == nil || g.sdk == nil || g.sdk.Live == nil {
		return nil, errors.New("gemini live is not configured")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, errors.New("voice model is not set")
	}
	return g.sdk.Live.Connect(ctx, model, cfg)
}

// Generate performs one GenerateContent request. Automatic continuation is
// off. The SDK retry budget on this client is one attempt.
func (g *Generator) Generate(ctx context.Context, req GenerateRequest) (GenerateResult, error) {
	if g == nil || g.sdk == nil {
		return GenerateResult{}, ErrDisabled
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return GenerateResult{}, errors.New("reflection model is not set")
	}
	contents := make([]*genai.Content, 0, len(req.Turns))
	for _, turn := range req.Turns {
		if content := toContent(turn); content != nil {
			contents = append(contents, content)
		}
	}
	if len(contents) == 0 {
		return GenerateResult{}, errors.New("reflection request has no content")
	}
	off := false
	cfg := &genai.GenerateContentConfig{AutomaticContinuation: &off}
	if req.MaxOutputTokens > 0 {
		cfg.MaxOutputTokens = req.MaxOutputTokens
	}
	if req.ThinkingBudget > 0 {
		budget := req.ThinkingBudget
		cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingBudget: &budget}
	}
	if system := strings.TrimSpace(req.System); system != "" {
		cfg.SystemInstruction = &genai.Content{Parts: []*genai.Part{{Text: system}}}
	}
	if len(req.Tools) > 0 {
		decls := make([]*genai.FunctionDeclaration, 0, len(req.Tools))
		for _, tool := range req.Tools {
			schema := tool.Schema
			if schema == nil {
				schema = map[string]any{"type": "object"}
			}
			decls = append(decls, &genai.FunctionDeclaration{
				Name:                 tool.Name,
				Description:          tool.Description,
				ParametersJsonSchema: schema,
			})
		}
		cfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
		fc := &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeAuto}
		if name := strings.TrimSpace(req.ForceTool); name != "" {
			fc = &genai.FunctionCallingConfig{
				Mode:                 genai.FunctionCallingConfigModeAny,
				AllowedFunctionNames: []string{name},
			}
		}
		cfg.ToolConfig = &genai.ToolConfig{FunctionCallingConfig: fc}
	}
	started := time.Now()
	resp, err := g.sdk.Models.GenerateContent(ctx, model, contents, cfg)
	latency := time.Since(started)
	if err != nil {
		g.log.Warn().Str("method", "generateContent").Str("model", model).Dur("latency", latency).Msg("generateContent failed")
		return GenerateResult{}, classifyGenerateError(err)
	}
	out := decodeGenerate(model, resp)
	g.log.Info().
		Str("method", "generateContent").
		Str("model", model).
		Str("reportedModel", out.ReportedModel).
		Bool("usageKnown", out.UsageKnown).
		Int("inputTokens", out.InputTokens).
		Int("outputTokens", out.OutputTokens).
		Int("calls", len(out.Calls)).
		Dur("latency", latency).
		Msg("generateContent")
	return out, nil
}

func classifyGenerateError(err error) error {
	var api genai.APIError
	if errors.As(err, &api) && transientCode(api.Code) {
		return &TransientError{Code: api.Code, Status: api.Status, Message: api.Message}
	}
	var apiPtr *genai.APIError
	if errors.As(err, &apiPtr) && apiPtr != nil && transientCode(apiPtr.Code) {
		return &TransientError{Code: apiPtr.Code, Status: apiPtr.Status, Message: apiPtr.Message}
	}
	return err
}

func transientCode(code int) bool {
	return code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

func decodeGenerate(requested string, resp *genai.GenerateContentResponse) GenerateResult {
	out := GenerateResult{ReportedModel: requested}
	if resp == nil {
		return out
	}
	if resp.ModelVersion != "" {
		out.ReportedModel = resp.ModelVersion
	}
	if resp.UsageMetadata != nil {
		u := resp.UsageMetadata
		out.UsageKnown = true
		out.InputTokens = int(u.PromptTokenCount + u.ToolUsePromptTokenCount)
		out.CandidateTokens = int(u.CandidatesTokenCount)
		out.ThinkingTokens = int(u.ThoughtsTokenCount)
		out.OutputTokens = out.CandidateTokens + out.ThinkingTokens
		out.SplitKnown = true
		if out.InputTokens == 0 && out.OutputTokens == 0 && u.TotalTokenCount > 0 {
			// The split is missing. Keep the total out of the priced fields.
			out.SplitKnown = false
			out.OutputTokens = int(u.TotalTokenCount)
		}
	}
	if len(resp.Candidates) == 0 || resp.Candidates[0] == nil || resp.Candidates[0].Content == nil {
		return out
	}
	out.Raw = resp.Candidates[0].Content
	var b strings.Builder
	for _, part := range resp.Candidates[0].Content.Parts {
		if part == nil {
			continue
		}
		if part.Text != "" && !part.Thought {
			b.WriteString(part.Text)
		}
		if part.FunctionCall != nil {
			out.Calls = append(out.Calls, FunctionCall{
				ID:   part.FunctionCall.ID,
				Name: part.FunctionCall.Name,
				Args: part.FunctionCall.Args,
			})
		}
	}
	out.Text = strings.TrimSpace(b.String())
	return out
}

func toContent(turn Turn) *genai.Content {
	switch turn.Role {
	case "model":
		if turn.Raw != nil {
			return turn.Raw
		}
		content := &genai.Content{Role: genai.RoleModel}
		if turn.Text != "" {
			content.Parts = append(content.Parts, &genai.Part{Text: turn.Text})
		}
		for _, call := range turn.Calls {
			content.Parts = append(content.Parts, &genai.Part{FunctionCall: &genai.FunctionCall{
				ID: call.ID, Name: call.Name, Args: call.Args,
			}})
		}
		if len(content.Parts) == 0 {
			return nil
		}
		return content
	case "tool":
		content := &genai.Content{Role: genai.RoleUser}
		for _, result := range turn.Results {
			content.Parts = append(content.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{
				ID: result.ID, Name: result.Name, Response: result.Response,
			}})
		}
		if len(content.Parts) == 0 {
			return nil
		}
		return content
	default:
		if strings.TrimSpace(turn.Text) == "" {
			return nil
		}
		return &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{Text: turn.Text}}}
	}
}
