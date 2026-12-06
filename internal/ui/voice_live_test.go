//go:build live

package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/genai"

	"github.com/dstekanov/alwayson-learn/internal/gemini"
)

func TestLiveVoiceSession(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if key == "" {
		t.Fatal("GEMINI_API_KEY is not set")
	}
	gen, err := gemini.NewGenerator(key, zerolog.New(os.Stderr))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sess, err := gen.WithComponent("gemini-voice").ConnectLive(ctx, "gemini-3.8-live", &genai.LiveConnectConfig{
		ResponseModalities: []genai.Modality{genai.ModalityAudio},
		SystemInstruction:  &genai.Content{Parts: []*genai.Part{{Text: "Reply with one short spoken word: ready."}}},
	})
	if err != nil {
		t.Fatalf("live connect blocker: %v", err)
	}
	defer sess.Close()
	if err := sess.SendRealtimeInput(genai.LiveRealtimeInput{Text: "Say ready."}); err != nil {
		t.Fatalf("live send blocker: %v", err)
	}
	deadline := time.After(40 * time.Second)
	var audio int
	for {
		select {
		case <-deadline:
			if audio == 0 {
				t.Fatal("live session blocker: no audio before the deadline")
			}
			return
		default:
		}
		msg, err := sess.Receive()
		if err != nil {
			if audio > 0 {
				t.Logf("live session ended after %d audio bytes: %v", audio, err)
				return
			}
			t.Fatalf("live receive blocker: %v", err)
		}
		if msg == nil || msg.ServerContent == nil || msg.ServerContent.ModelTurn == nil {
			if msg != nil && msg.ServerContent != nil && msg.ServerContent.TurnComplete && audio > 0 {
				t.Logf("live audio bytes=%d", audio)
				return
			}
			continue
		}
		for _, part := range msg.ServerContent.ModelTurn.Parts {
			if part != nil && part.InlineData != nil {
				audio += len(part.InlineData.Data)
			}
		}
		if audio > 0 && msg.ServerContent.TurnComplete {
			t.Logf("live model=gemini-3.8-live audio_bytes=%d", audio)
			return
		}
	}
}
