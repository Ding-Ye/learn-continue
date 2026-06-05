package main

// provider.go — the provider abstraction.
//
// s01 already had a streaming chat call behind an `LLM` interface, but it was
// a SINGLE method (StreamChat) and the CLI hand-wired which concrete provider
// to build. s02 generalizes that into the shape Continue's `core/llm` layer
// actually has:
//
//   - one interface (LLM) that EVERY backend satisfies — upstream's BaseLLM
//     (core/llm/index.ts L91). The chat loop depends only on this contract,
//     never on a concrete provider.
//   - a derived convenience method (Complete) that upstream implements ONCE on
//     the base class by draining the stream (BaseLLM._complete, index.ts
//     L1456-1466). We do the same with a free helper so each provider gets it
//     for free.
//   - tools threaded through StreamChat, so a streamed reply can include a
//     `tool_use` block (Anthropic.ts handleResponse, L366-385). s06 executes
//     these; here we only surface them on the channel.
//
// As in s01 we keep the wire shape Anthropic-style (role + content[] of tagged
// ContentBlocks) and model the stream as a *receive-only channel of
// StreamChunk* + a context.Context for cancellation — the Go analogue of TS
// `AsyncGenerator<T>` + `AbortSignal`. registry.go adds constructLLM(name,…),
// the construct-by-name payoff of this abstraction.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ----------------------------------------------------------- canonical types
// Each session redeclares the small slice of shared types it needs (no shared
// import path). These mirror the catalog in .learn/plan.md.

// Message is a single turn in the conversation. Anthropic's API takes a list
// of these (alternating user / assistant) plus an optional system prompt.
// (Mirrors core/index.d.ts ChatMessage, flattened onto Anthropic's
// role + content[] wire shape.)
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system" | "tool"
	Content []ContentBlock `json:"content"`
}

// ContentBlock is one item inside a message — a tagged union over Type. The
// JSON encoder relies on `omitempty` to suppress fields that don't apply to a
// given block type. (core/llm/llms/Anthropic.ts convertMessageContentToBlocks,
// L88-129.)
type ContentBlock struct {
	Type  string                 `json:"type"` // "text" | "tool_use" | "tool_result"
	Text  string                 `json:"text,omitempty"`
	ID    string                 `json:"id,omitempty"`    // tool_use id
	Name  string                 `json:"name,omitempty"`  // tool_use name
	Input map[string]interface{} `json:"input,omitempty"` // tool_use args

	ToolUseID   string      `json:"tool_use_id,omitempty"` // tool_result link
	ToolContent interface{} `json:"content,omitempty"`     // tool_result body
}

// ToolSchema is a function definition sent to the model so it knows what it may
// call (core/index.d.ts Tool.function, L1134). New in s02: tools are part of
// the request, even though s02 only surfaces tool_use on the channel — s06
// executes them.
type ToolSchema struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

// StreamChunk is one streamed delta — the unit sent on the channel returned by
// StreamChat. It mirrors the events a provider yields while decoding its SSE
// stream (Anthropic.ts handleResponse, L346-385). Type is "text" for a text
// delta, "tool_use" for a completed tool call (carried in ToolUse), "done" for
// the terminal marker, or "error" when Err is set.
type StreamChunk struct {
	Type    string        `json:"type"` // "text" | "tool_use" | "done" | "error"
	Text    string        `json:"text,omitempty"`
	ToolUse *ContentBlock `json:"tool_use,omitempty"`
	Err     error         `json:"-"`
}

// LLM is the pluggable backend contract — the s02 generalization of s01's
// single-method interface. Upstream's BaseLLM (core/llm/index.ts L91) is an
// abstract class with the same job: hide provider diversity behind one API so
// the chat loop is written once.
//
//   - StreamChat returns a receive-only channel of chunks (the Go analogue of
//     TS AsyncGenerator). Implementations MUST close the channel when the
//     stream ends and SHOULD stop producing when ctx is cancelled.
//   - Complete is the non-streaming convenience: collect the whole reply into
//     one string. Upstream defines it ONCE on the base class by draining the
//     stream (BaseLLM._complete, L1456-1466); we get the same single
//     definition via the Complete free function below, so providers only ever
//     implement StreamChat.
//   - Name reports the provider id (upstream's static providerName, L92) — the
//     key the registry constructs by.
type LLM interface {
	StreamChat(ctx context.Context, system string, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
	Complete(ctx context.Context, system string, messages []Message) (string, error)
	Name() string
}

// Complete drains a provider's StreamChat into a single assembled string. This
// is the one place the "collect the stream" logic lives — every provider's
// Complete method delegates here, exactly as upstream's BaseLLM._complete loops
// over _streamComplete once for all subclasses (core/llm/index.ts L1456-1466).
func Complete(ctx context.Context, p LLM, system string, messages []Message) (string, error) {
	stream, err := p.StreamChat(ctx, system, messages, nil)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			sb.WriteString(chunk.Text)
		case "error":
			return sb.String(), chunk.Err
		}
	}
	if err := ctx.Err(); err != nil {
		return sb.String(), err
	}
	return sb.String(), nil
}

// ---------------------------------------------------------------- wire types

// createMessageRequest is the JSON body POSTed to Anthropic /v1/messages. We
// always set Stream:true. Tools is new vs s01: when non-empty the model may
// answer with a tool_use block instead of (or alongside) text.
type createMessageRequest struct {
	Model     string       `json:"model"`
	MaxTokens int          `json:"max_tokens"`
	System    string       `json:"system,omitempty"`
	Messages  []Message    `json:"messages"`
	Tools     []ToolSchema `json:"tools,omitempty"`
	Stream    bool         `json:"stream"`
}

// ---------------------------------------------------------- AnthropicProvider

// AnthropicProvider speaks Anthropic's native Messages API and decodes its
// Server-Sent-Events stream into StreamChunks. It is the s02 evolution of
// upstream's Anthropic class (core/llm/llms/Anthropic.ts L35), which extends
// BaseLLM — here it satisfies the LLM interface instead.
type AnthropicProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

// NewAnthropicProvider builds a provider. baseURL defaults to the public API
// but is overridable so tests can point at an httptest.Server.
func NewAnthropicProvider(apiKey, model, baseURL string) *AnthropicProvider {
	if model == "" {
		model = "claude-sonnet-4-6"
	}
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	return &AnthropicProvider{
		apiKey:  apiKey,
		model:   model,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 120 * time.Second},
	}
}

// Name reports the provider id — upstream's static providerName (Anthropic.ts
// L36). This is the string the registry maps to NewAnthropicProvider.
func (a *AnthropicProvider) Name() string { return "anthropic" }

// Complete delegates to the shared collector, so AnthropicProvider gets the
// non-streaming method without reimplementing the drain loop.
func (a *AnthropicProvider) Complete(ctx context.Context, system string, messages []Message) (string, error) {
	return Complete(ctx, a, system, messages)
}

// StreamChat encodes the request (Anthropic-native, no translation needed),
// POSTs it, and hands the response body to the SSE decoder. The HTTP
// round-trip happens synchronously — a bad status is reported as the error
// return, before any chunk — then a goroutine pumps decoded deltas onto the
// channel.
func (a *AnthropicProvider) StreamChat(ctx context.Context, system string, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error) {
	reqBody := encodeAnthropicRequest(a.model, system, messages, tools)
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		a.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", a.apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("anthropic API %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	out := make(chan StreamChunk)
	go decodeAnthropicSSE(ctx, resp.Body, out)
	return out, nil
}

// encodeAnthropicRequest builds the request body. Split out from StreamChat so
// a test can assert the exact wire shape without a live HTTP call.
func encodeAnthropicRequest(model, system string, messages []Message, tools []ToolSchema) createMessageRequest {
	return createMessageRequest{
		Model:     model,
		MaxTokens: 4096,
		System:    system,
		Messages:  messages,
		Tools:     tools,
		Stream:    true,
	}
}

// decodeAnthropicSSE reads an Anthropic event stream and emits chunks.
//
// The wire format is a sequence of SSE events; we decode the data lines. The
// `type` field tells us what happened:
//
//	content_block_start + content_block.type=="tool_use" → start a tool call
//	content_block_delta + delta.type=="text_delta"        → a piece of text
//	content_block_delta + delta.type=="input_json_delta"  → tool args (accumulated)
//	content_block_stop                                    → flush a pending tool call
//	message_stop                                          → the stream is over
//
// Tool-call assembly mirrors Anthropic.ts handleResponse (L331-390): the id and
// name arrive on content_block_start, the JSON arguments stream in as
// input_json_delta fragments, and we emit one tool_use chunk on block stop.
func decodeAnthropicSSE(ctx context.Context, r io.ReadCloser, out chan<- StreamChunk) {
	defer close(out)
	defer r.Close()

	scanner := bufio.NewScanner(r)
	// SSE data lines can be large; give the scanner room beyond the 64KB default.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var toolID, toolName string
	var toolArgs strings.Builder

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue // skip "event:" lines, blank separators, comments
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}

		var ev anthropicEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue // tolerate keep-alive / unknown frames
		}

		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				toolID = ev.ContentBlock.ID
				toolName = ev.ContentBlock.Name
				toolArgs.Reset()
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text != "" {
					if !emit(ctx, out, StreamChunk{Type: "text", Text: ev.Delta.Text}) {
						return
					}
				}
			case "input_json_delta":
				toolArgs.WriteString(ev.Delta.PartialJSON)
			}
		case "content_block_stop":
			if toolName != "" {
				if !emit(ctx, out, makeToolUseChunk(toolID, toolName, toolArgs.String())) {
					return
				}
				toolID, toolName = "", ""
				toolArgs.Reset()
			}
		case "message_stop":
			emit(ctx, out, StreamChunk{Type: "done"})
			return
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		emit(ctx, out, StreamChunk{Type: "error", Err: fmt.Errorf("read stream: %w", err)})
		return
	}
	// Stream closed without an explicit message_stop — still signal completion.
	emit(ctx, out, StreamChunk{Type: "done"})
}

// makeToolUseChunk turns the accumulated id/name/args into a tool_use chunk,
// parsing the streamed JSON arguments into a map (empty args → empty map).
func makeToolUseChunk(id, name, args string) StreamChunk {
	input := map[string]interface{}{}
	if strings.TrimSpace(args) != "" {
		_ = json.Unmarshal([]byte(args), &input)
	}
	return StreamChunk{
		Type:    "tool_use",
		ToolUse: &ContentBlock{Type: "tool_use", ID: id, Name: name, Input: input},
	}
}

// anthropicEvent is the subset of the SSE event JSON we decode.
type anthropicEvent struct {
	Type         string `json:"type"`
	ContentBlock struct {
		Type string `json:"type"` // "text" | "tool_use"
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"` // "text_delta" | "input_json_delta"
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
}

// emit sends a chunk unless ctx is cancelled first. Returns false if the caller
// should stop producing (cancellation). Centralising the select means every
// provider honours context cancellation the same way.
func emit(ctx context.Context, out chan<- StreamChunk, c StreamChunk) bool {
	select {
	case out <- c:
		return true
	case <-ctx.Done():
		return false
	}
}

// compile-time assertion: AnthropicProvider satisfies the LLM contract. The
// OpenAI assertion lives in provider_openai.go.
var _ LLM = (*AnthropicProvider)(nil)
