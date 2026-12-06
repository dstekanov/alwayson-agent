package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Approval is one locally trusted prompt. The SHA-256 covers the exact
// UTF-8 bytes of the seed text, including its version line. A memory note
// is accepted only when its full text matches an entry. The note's own
// prompt_hash attribute is not an entry.
type Approval struct {
	Version string
	SHA256  string
}

// registry is the trust anchor for the reflection system prompt.
// docs/reflection-system-prompt.md version p07-1, TrimSpace of the file bytes.
// The chat prompt is a separate entry. MatchApproved does not accept it.
var registry = []Approval{
	{Version: "p07-1", SHA256: "2f42ed09c59f6648cfb2d6d4cca5f142d006983816eeca4e35888d1da9bb8d01"},
}

// Registry returns a copy of the approved version and digest pairs.
func Registry() []Approval {
	out := make([]Approval, len(registry))
	copy(out, registry)
	return out
}

// MatchApproved reports whether text is an approved prompt. The digest is
// computed here. A hash supplied beside the text is not consulted.
func MatchApproved(text string) (Approval, bool) {
	version, ok := VersionLine(text)
	if !ok {
		return Approval{}, false
	}
	sum := Hash(text)
	for _, item := range registry {
		if item.SHA256 == sum && item.Version == version {
			return item, true
		}
	}
	return Approval{}, false
}

// Hash is the hex SHA-256 of text's exact bytes.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// VersionLine reads the leading "version: <token>" line.
func VersionLine(text string) (string, bool) {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(line)
	version, ok := strings.CutPrefix(line, "version:")
	version = strings.TrimSpace(version)
	if !ok || version == "" || strings.ContainsAny(version, " \t") {
		return "", false
	}
	return version, true
}
