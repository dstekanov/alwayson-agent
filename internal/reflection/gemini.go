package reflection

import (
	"context"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"google.golang.org/genai"
)

// GeminiModel adapts the GenerateContent client. It does not call Decide.
type GeminiModel struct {
	Gen *gemini.Generator
}

// Generate implements Model.
func (m GeminiModel) Generate(ctx context.Context, req Request) (Response, error) {
	if m.Gen == nil {
		return Response{}, gemini.ErrDisabled
	}
	turns := make([]gemini.Turn, 0, len(req.Turns))
	for _, turn := range req.Turns {
		item := gemini.Turn{Role: turn.Role, Text: turn.Text}
		if raw, ok := turn.Raw.(*genai.Content); ok {
			item.Raw = raw
		}
		for _, call := range turn.Calls {
			item.Calls = append(item.Calls, gemini.FunctionCall{ID: call.ID, Name: call.Name, Args: call.Args})
		}
		for _, result := range turn.Results {
			item.Results = append(item.Results, gemini.FunctionResult{ID: result.ID, Name: result.Name, Response: result.Response})
		}
		turns = append(turns, item)
	}
	tools := make([]gemini.Tool, 0, len(req.Tools))
	for _, tool := range req.Tools {
		tools = append(tools, gemini.Tool{Name: tool.Name, Description: tool.Description, Schema: tool.Schema})
	}
	out, err := m.Gen.Generate(ctx, gemini.GenerateRequest{
		Model: req.Model, System: req.System, Turns: turns, Tools: tools, ForceTool: req.ForceTool,
		MaxOutputTokens: req.MaxOutputTokens, ThinkingBudget: req.ThinkingBudget,
	})
	if err != nil {
		return Response{}, err
	}
	resp := Response{
		ReportedModel:   out.ReportedModel,
		Text:            out.Text,
		InputTokens:     out.InputTokens,
		OutputTokens:    out.OutputTokens,
		CandidateTokens: out.CandidateTokens,
		ThinkingTokens:  out.ThinkingTokens,
		SplitKnown:      out.SplitKnown,
		UsageKnown:      out.UsageKnown,
		Raw:             out.Raw,
	}
	for _, call := range out.Calls {
		resp.Calls = append(resp.Calls, ToolCall{ID: call.ID, Name: call.Name, Args: call.Args})
	}
	return resp, nil
}
