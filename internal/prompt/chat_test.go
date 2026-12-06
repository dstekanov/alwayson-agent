package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatPromptIsSeparateFromReflection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "chat-system-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	approved, ok := MatchChat(text)
	if !ok || approved.Version != "p10-1" || approved.SHA256 != Hash(text) {
		t.Fatalf("chat = %+v ok=%v hash=%s", approved, ok, Hash(text))
	}
	if _, ok := MatchApproved(text); ok {
		t.Fatal("reflection registry accepted the chat prompt")
	}
	reflection, err := os.ReadFile(filepath.Join("..", "..", "docs", "reflection-system-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := MatchChat(strings.TrimSpace(string(reflection))); ok {
		t.Fatal("chat registry accepted the reflection prompt")
	}
}
