package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/genai"

	"github.com/dstekanov/alwayson-learn/internal/usage"
)

// LiveSession is the Gemini Live connection the voice proxy uses.
type LiveSession interface {
	SendRealtimeInput(genai.LiveRealtimeInput) error
	SendToolResponse(genai.LiveToolResponseInput) error
	Receive() (*genai.LiveServerMessage, error)
	Close() error
}

// LiveDialer opens a Live session. The API key stays inside the dialer.
type LiveDialer func(ctx context.Context, cfg *genai.LiveConnectConfig) (LiveSession, error)

const (
	voiceMaxSession = 10 * time.Minute
	voiceReadLimit  = 1 << 20
)

type voiceIn struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type voiceOut struct {
	Type  string `json:"type"`
	Role  string `json:"role,omitempty"`
	Text  string `json:"text,omitempty"`
	Name  string `json:"name,omitempty"`
	Model string `json:"model,omitempty"`
}

func (o Options) voice(w http.ResponseWriter, r *http.Request) {
	if o.Live == nil || o.Chat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "voice is disabled"})
		return
	}
	upgrader := websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10, CheckOrigin: sameOrigin}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		o.Log.Debug().Str("err", "voice upgrade failed").Msg("voice upgrade failed")
		return
	}
	defer conn.Close()
	conn.SetReadLimit(voiceReadLimit)
	var writeMu sync.Mutex
	send := func(kind int, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(kind, payload)
	}
	sendJSON := func(v voiceOut) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return send(websocket.TextMessage, raw)
	}
	instructions, err := o.Chat.Instructions(r.Context())
	if err != nil {
		_ = sendJSON(voiceOut{Type: "error", Text: err.Error()})
		return
	}
	lease, capErr := o.reserveVoice()
	if capErr != nil {
		_ = sendJSON(voiceOut{Type: "error", Text: usage.UserMessage(capErr)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), voiceMaxSession)
	defer cancel()
	started := time.Now()
	totals := &voiceTotals{}
	sess, err := o.Live(ctx, liveConfig(instructions, o.VoiceModel))
	if err != nil {
		o.finishVoice(lease, started, totals, true)
		o.Log.Warn().Str("model", o.VoiceModel).Str("err", "live connect failed").Msg("voice connect failed")
		_ = sendJSON(voiceOut{Type: "error", Text: "live connect failed: " + err.Error()})
		return
	}
	defer sess.Close()
	defer o.finishVoice(lease, started, totals, false)
	o.Log.Info().Str("model", o.VoiceModel).Msg("voice session started")
	_ = sendJSON(voiceOut{Type: "ready", Model: o.VoiceModel})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		o.pumpLive(ctx, sess, totals, send, sendJSON)
	}()
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			cancel()
			break
		}
		switch kind {
		case websocket.BinaryMessage:
			if len(data) == 0 {
				continue
			}
			totals.addAudio(len(data))
			if err := sess.SendRealtimeInput(genai.LiveRealtimeInput{
				Audio: &genai.Blob{Data: data, MIMEType: "audio/pcm;rate=16000"},
			}); err != nil {
				_ = sendJSON(voiceOut{Type: "error", Text: "send audio failed"})
				cancel()
			}
		case websocket.TextMessage:
			var in voiceIn
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			switch in.Type {
			case "stop", "end":
				_ = sess.SendRealtimeInput(genai.LiveRealtimeInput{AudioStreamEnd: true})
				cancel()
			case "text":
				text := strings.TrimSpace(in.Text)
				if text == "" || len(text) > 2000 {
					continue
				}
				if err := sess.SendRealtimeInput(genai.LiveRealtimeInput{Text: text}); err != nil {
					_ = sendJSON(voiceOut{Type: "error", Text: "send text failed"})
					cancel()
				}
			}
		}
	}
	<-done
}

func (o Options) pumpLive(ctx context.Context, sess LiveSession, totals *voiceTotals, send func(int, []byte) error, sendJSON func(voiceOut) error) {
	for {
		if ctx.Err() != nil {
			return
		}
		msg, err := sess.Receive()
		if err != nil {
			if ctx.Err() == nil {
				_ = sendJSON(voiceOut{Type: "error", Text: "live session ended"})
			}
			return
		}
		if msg == nil {
			continue
		}
		totals.note(msg.UsageMetadata)
		if msg.ToolCall != nil {
			o.answerTools(ctx, sess, msg.ToolCall, sendJSON)
		}
		if msg.ServerContent == nil {
			continue
		}
		content := msg.ServerContent
		if content.InputTranscription != nil && content.InputTranscription.Text != "" {
			_ = sendJSON(voiceOut{Type: "transcript", Role: "user", Text: content.InputTranscription.Text})
		}
		if content.OutputTranscription != nil && content.OutputTranscription.Text != "" {
			_ = sendJSON(voiceOut{Type: "transcript", Role: "model", Text: content.OutputTranscription.Text})
		}
		if content.ModelTurn != nil {
			for _, part := range content.ModelTurn.Parts {
				if part == nil {
					continue
				}
				if part.Text != "" && !part.Thought {
					_ = sendJSON(voiceOut{Type: "text", Role: "model", Text: part.Text})
				}
				if part.InlineData != nil && len(part.InlineData.Data) > 0 {
					_ = send(websocket.BinaryMessage, part.InlineData.Data)
				}
			}
		}
		if content.TurnComplete {
			_ = sendJSON(voiceOut{Type: "turn_complete"})
		}
	}
}

func (o Options) answerTools(ctx context.Context, sess LiveSession, call *genai.LiveServerToolCall, sendJSON func(voiceOut) error) {
	if call == nil {
		return
	}
	var responses []*genai.FunctionResponse
	for _, fn := range call.FunctionCalls {
		if fn == nil {
			continue
		}
		_ = sendJSON(voiceOut{Type: "tool", Name: fn.Name})
		body := map[string]any{"error": "tool is not in the read-only allowlist"}
		if o.Tools != nil && voiceAllowed(fn.Name) {
			out, err := o.Tools.Call(ctx, fn.Name, fn.Args)
			if err != nil {
				body = map[string]any{"error": err.Error()}
			} else if out != nil {
				body = out
			} else {
				body = map[string]any{}
			}
		}
		responses = append(responses, &genai.FunctionResponse{ID: fn.ID, Name: fn.Name, Response: body})
	}
	if len(responses) == 0 {
		return
	}
	_ = sess.SendToolResponse(genai.LiveToolResponseInput{FunctionResponses: responses})
}

type voiceTotals struct {
	mu    sync.Mutex
	audio int64
	in    int64
	out   int64
	think int64
	total int64
	split bool
	seen  bool
}

func (v *voiceTotals) addAudio(n int) {
	if v == nil || n <= 0 {
		return
	}
	v.mu.Lock()
	v.audio += int64(n)
	v.mu.Unlock()
}

func (v *voiceTotals) note(u *genai.UsageMetadata) {
	if v == nil || u == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	total := int64(u.TotalTokenCount)
	if v.seen && total < v.total {
		return
	}
	v.seen = true
	v.total = total
	v.in = int64(u.PromptTokenCount + u.ToolUsePromptTokenCount)
	v.out = int64(u.ResponseTokenCount)
	v.think = int64(u.ThoughtsTokenCount)
	v.split = v.in > 0 || v.out > 0 || v.think > 0
}

func (o Options) reserveVoice() (usage.Lease, error) {
	if o.Usage == nil {
		return usage.Lease{}, nil
	}
	return o.Usage.Begin(o.VoiceModel, usage.ComponentVoice, 0)
}

func (o Options) finishVoice(lease usage.Lease, started time.Time, totals *voiceTotals, failed bool) {
	if o.Usage == nil {
		return
	}
	act := usage.Actual{Err: failed, Latency: time.Since(started)}
	if !failed {
		act.Voice = act.Latency
	}
	if totals != nil {
		totals.mu.Lock()
		act.AudioBytes = totals.audio
		if totals.split {
			in, out, think := totals.in, totals.out, totals.think
			act.Input, act.Output, act.Thinking = &in, &out, &think
		} else if totals.seen && totals.total > 0 {
			total := totals.total
			act.Unsplit = &total
		}
		totals.mu.Unlock()
	}
	o.Usage.Finish(lease, act)
}

func voiceAllowed(name string) bool {
	switch name {
	case "get_version", "get_issues", "get_events", "get_services", "get_health", "get_dependencies", "get_usage", "get_rules", "get_predictions":
		return true
	default:
		return false
	}
}

func liveConfig(instructions, model string) *genai.LiveConnectConfig {
	decls := []*genai.FunctionDeclaration{}
	for _, name := range []string{"get_version", "get_issues", "get_events", "get_services", "get_health", "get_dependencies", "get_usage", "get_rules", "get_predictions"} {
		decls = append(decls, &genai.FunctionDeclaration{
			Name:                 name,
			Description:          "Read-only alwayson tool " + name,
			ParametersJsonSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}
	_ = model
	return &genai.LiveConnectConfig{
		ResponseModalities:       []genai.Modality{genai.ModalityAudio},
		SystemInstruction:        &genai.Content{Parts: []*genai.Part{{Text: instructions}}},
		Tools:                    []*genai.Tool{{FunctionDeclarations: decls}},
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
	}
}

func sameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
