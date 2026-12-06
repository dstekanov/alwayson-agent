package prompt

// ChatKey is the flag value whose memory_key is prompt:chat-system-prompt.
const ChatKey = "chat-system-prompt"

// chatApproval is docs/chat-system-prompt.md version p10-1, TrimSpace of the file.
var chatApproval = Approval{
	Version: "p10-1",
	SHA256:  "b4dcd47040ac82813b8d335cc26b93730652a0217705f3f5acbaa6f41cd760a2",
}

// MatchChat reports whether text is the approved chat prompt.
// The reflection registry is not consulted.
func MatchChat(text string) (Approval, bool) {
	version, ok := VersionLine(text)
	if !ok {
		return Approval{}, false
	}
	sum := Hash(text)
	if version == chatApproval.Version && sum == chatApproval.SHA256 {
		return chatApproval, true
	}
	return Approval{}, false
}
