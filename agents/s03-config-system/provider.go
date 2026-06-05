package main

// provider.go — the small slice of the shared types catalog that s03 needs.
//
// Every chapter in learn-continue is a self-contained Go module and redeclares
// only the canonical types it uses (no shared import path). s03 is about the
// *config* layer that sits in front of the providers from s02, so it needs:
//
//   - ConfigModel  — one model entry resolved by role (the star of this chapter)
//   - the LLM contract + its message/chunk shapes, so the config can hand back a
//     ready-to-use provider instance via a providerName -> constructor factory.
//
// The canonical definitions are copied verbatim from `.learn/plan.md`
// ("Shared types catalog"), which was validated with `gofmt -e`.

import "context"

// Message — one conversation turn (mirrors core/index.d.ts ChatMessage union,
// flattened onto Anthropic's role+content[] wire shape).
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system" | "tool"
	Content []ContentBlock `json:"content"`
}

// ContentBlock — tagged union over Type: text | tool_use | tool_result.
// (core/llm/llms/Anthropic.ts convertMessageContentToBlocks, L88-129)
type ContentBlock struct {
	Type        string                 `json:"type"`
	Text        string                 `json:"text,omitempty"`
	ID          string                 `json:"id,omitempty"`          // tool_use id
	Name        string                 `json:"name,omitempty"`        // tool_use name
	Input       map[string]interface{} `json:"input,omitempty"`       // tool_use args
	ToolUseID   string                 `json:"tool_use_id,omitempty"` // tool_result link
	ToolContent interface{}            `json:"content,omitempty"`     // tool_result body
}

// ToolSchema — function definition sent to the model (core/index.d.ts Tool.function, L1134).
type ToolSchema struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

// StreamChunk — one streamed delta (the unit on the channel returned by StreamChat;
// mirrors Anthropic.ts handleResponse yields, L346-385).
type StreamChunk struct {
	Type    string        `json:"type"` // "text" | "tool_use" | "done"
	Text    string        `json:"text,omitempty"`
	ToolUse *ContentBlock `json:"tool_use,omitempty"`
	Err     error         `json:"-"`
}

// LLM / Provider — the pluggable backend contract. StreamChat returns a channel of
// chunks, the Go-idiomatic analogue of TS AsyncGenerator (core/llm/index.ts BaseLLM, L91).
//
// In s02 this interface was satisfied by AnthropicProvider / OpenAIProvider, each
// built directly in main from a CLI flag. In s03 nobody constructs a provider by
// hand: the config picks the providerName and the factory builds the right one.
type LLM interface {
	StreamChat(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
}

// ConfigModel — one model entry resolved by role (core/config/load.ts modelsByRole, L519).
//
// This is the canonical shape from the shared catalog. It is exactly what one
// element of the YAML/JSON `models:` list deserializes into. `Role` is the field
// the whole chapter turns on: chat | edit | autocomplete | embed | rerank.
type ConfigModel struct {
	Title    string `json:"title"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	APIKey   string `json:"apiKey,omitempty"`
	Role     string `json:"role"` // chat | autocomplete | embed | rerank | edit
}

// ---------------------------------------------------------------------------
// A tiny offline provider so the config factory has something real to return.
//
// s02 already taught the Anthropic/OpenAI SSE decode; s03 is about *selection*,
// not wire formats. So the factory wires up a deterministic FakeProvider that
// replays a canned reply. This keeps `go run .` and `go test` network-free while
// still proving the end-to-end path: config -> role -> factory -> LLM.StreamChat.
// ---------------------------------------------------------------------------

// FakeProvider is a deterministic, offline LLM. It carries the resolved model id
// so the demo can show *which* model a role mapped to.
type FakeProvider struct {
	ProviderName string
	ModelID      string
	Reply        string
}

// StreamChat emits the canned reply as a single text chunk, then "done". It never
// touches the network, so it is safe in tests and in the `-config` demo.
func (f *FakeProvider) StreamChat(ctx context.Context, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error) {
	out := make(chan StreamChunk)
	go func() {
		defer close(out)
		reply := f.Reply
		if reply == "" {
			reply = "(no reply configured)"
		}
		select {
		case out <- StreamChunk{Type: "text", Text: reply}:
		case <-ctx.Done():
			return
		}
		select {
		case out <- StreamChunk{Type: "done"}:
		case <-ctx.Done():
		}
	}()
	return out, nil
}

// compile-time proof FakeProvider satisfies the contract (the s02 pattern).
var _ LLM = (*FakeProvider)(nil)
