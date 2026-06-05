package main

// provider.go — the canonical types this chapter redeclares from the shared
// catalog. Each learn-continue session is its own Go module with no shared
// import path, so it copies *only* the slice of types it needs.
//
// s07 is the slash-command layer: a `/name args` line selects a named command
// that composes a prompt (from a template + the user's args + any @-style
// context items) and *optionally* streams an LLM reply. So the load-bearing
// types are:
//
//   - the chat shape (Message / ContentBlock / StreamChunk / LLM) carried from
//     s01–s02 so a command can actually stream a reply through a provider;
//   - ContextItem from s04 so a command can fold resolved context into its
//     prompt the way upstream prepends contextItems before running a command;
//   - the declarative SlashCommand struct from the shared catalog, used by the
//     YAML-style "custom command" path (see commands.go convertCustomCommand).
//
// Upstream mapping:
//   Message/Block   ← core/index.d.ts ChatMessage, Anthropic role+content[] shape
//   StreamChunk/LLM ← core/llm/index.ts BaseLLM.streamChat yields
//   ContextItem     ← core/index.d.ts ContextItem
//   SlashCommand    ← core/index.d.ts SlashCommandDescription / customSlashCommand.ts

import "context"

// Message is one conversation turn (Anthropic role + content[] wire shape). A
// composed slash-command prompt becomes a []Message before it hits the model.
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system"
	Content []ContentBlock `json:"content"`
}

// ContentBlock is one item inside a message — a tagged union over Type. s07 only
// uses the "text" variant; the shape stays compatible with later sessions.
type ContentBlock struct {
	Type string `json:"type"` // "text" | "tool_use" | "tool_result"
	Text string `json:"text,omitempty"`
}

// textMessage is a small constructor for a single-block text message.
func textMessage(role, text string) Message {
	return Message{Role: role, Content: []ContentBlock{{Type: "text", Text: text}}}
}

// StreamChunk is one streamed delta — the unit on the channel a command's run
// returns. Mirrors Anthropic.ts handleResponse yields; s07 only emits "text".
type StreamChunk struct {
	Type string `json:"type"` // "text" | "done"
	Text string `json:"text,omitempty"`
	Err  error  `json:"-"`
}

// LLM is the pluggable backend contract carried from s02. A command that wants
// to stream a model reply (e.g. /commit) calls StreamChat; a command that only
// rewrites the prompt (e.g. /edit) never touches it. StreamChat returns a
// channel of chunks — the Go analogue of TS's AsyncGenerator.
type LLM interface {
	StreamChat(ctx context.Context, messages []Message) (<-chan StreamChunk, error)
}

// ContextItem is a single retrieved context snippet, carried from s04. A slash
// command folds these into its prompt — e.g. /edit prepends the selected file
// so the model edits real code, not a description of it.
type ContextItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	URI         string `json:"uri,omitempty"`
}

// SlashCommand is the *declarative* form of a command, mirroring upstream's
// SlashCommandDescription / the object returned by convertCustomCommandToSlash-
// Command: a name, a help string, and a prompt template. This is how a user
// defines a command in config (YAML) without writing code — commands.go's
// templateCommand turns one of these into a runnable Command. The leading "/"
// is stripped from Name exactly as upstream does.
type SlashCommand struct {
	Name        string `json:"name"`        // handle typed after "/", no leading slash
	Description string `json:"description"` // one-line help for /help
	Prompt      string `json:"prompt"`      // template; {{input}} is replaced at run time
}
