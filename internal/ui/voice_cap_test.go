package ui

import (
	"testing"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/usage"
)

func TestVoiceCapRejectsBeforeTheSession(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	tr := usage.New(usage.Config{
		Defaults: usage.Limit{VoiceMin: 1},
		Now:      func() time.Time { return now },
	})
	lease, err := tr.Begin("gemini-3.8-live", usage.ComponentVoice, 0)
	if err != nil {
		t.Fatal(err)
	}
	tr.Finish(lease, usage.Actual{Voice: time.Minute})
	if _, err := (Options{Usage: tr, VoiceModel: "gemini-3.8-live"}).reserveVoice(); err == nil {
		t.Fatal("voice cap allowed another session")
	}
	if tr.Snapshot().Models[0].Requests != 1 {
		t.Fatalf("requests = %d", tr.Snapshot().Models[0].Requests)
	}
}
