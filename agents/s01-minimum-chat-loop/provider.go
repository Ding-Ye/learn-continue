package main

// provider.go — the shared types and the streaming Provider contract.
//
// This is the s01 baseline of Continue's `core/llm` layer. Upstream's
// `BaseLLM.streamChat` (core/llm/index.ts L1118) is a TypeScript async
// generator: `for await (const chunk of this._streamChat(...)) yield ...`.
// Go has no async generators, so we model the stream as a *receive-only
// channel of StreamChunk* plus a context.Context for cancellation. That
// pairing — `(<-chan T, error)` + `ctx` — is the idiomatic Go analogue of
// `AsyncGenerator<T>` + `AbortSignal`, and we reuse it for every later
// session.
//
// We deliberately keep the wire shape Anthropic-style (role + content[] of
// tagged ContentBlocks). s02 generalizes the provider abstraction further;
// s06 adds tool calling on top of these same blocks.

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

// Message is a single turn in the conversation. Anthropic's API takes a list
// of these (alternating user / assistant) plus an optional system prompt.
// (Mirrors core/index.d.ts ChatMessage, flattened onto Anthropic's
// role + content[] wire shape.)
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system"
	Content []ContentBlock `json:"content"`
}

// ContentBlock is one item inside a message. Anthropic's wire format is a
// tagged union over Type; the JSON encoder relies on `omitempty` to suppress
// fields that don't apply to a given block type. In s01 we only ever use the
// "text" variant — the tool_use / tool_result fields are here so the shape
// matches upstream and so s06 can light them up without changing the type.
type ContentBlock struct {
	Type  string                 `json:"type"` // "text" | "tool_use" | "tool_result"
	Text  string                 `json:"text,omitempty"`
	ID    string                 `json:"id,omitempty"`    // tool_use id
	Name  string                 `json:"name,omitempty"`  // tool_use name
	Input map[string]interface{} `json:"input,omitempty"` // tool_use args

	ToolUseID   string      `json:"tool_use_id,omitempty"` // tool_result link
	ToolContent interface{} `json:"content,omitempty"`     // tool_result body
}

// StreamChunk is one streamed delta — the unit sent on the channel returned
// by StreamChat. It mirrors the events a provider yields while decoding its
// SSE stream (Anthropic.ts handleResponse). Type is "text" for a text delta,
// "done" for the terminal marker, or "error" when Err is set.
type StreamChunk struct {
	Type string `json:"type"` // "text" | "done" | "error"
	Text string `json:"text,omitempty"`
	Err  error  `json:"-"`
}

// LLM / Provider — the pluggable backend contract. StreamChat returns a
// receive-only channel of chunks, the Go-idiomatic analogue of TS
// AsyncGenerator (core/llm/index.ts BaseLLM, L91). Implementations MUST
// close the channel when the stream ends, and SHOULD stop producing when
// ctx is cancelled. s02 adds a second concrete provider behind this same
// interface; here we have AnthropicProvider plus OpenAIProvider.
type LLM interface {
	StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error)
}

// Provider is an alias spelling of LLM used in user-facing code, matching
// upstream's "provider" vocabulary. Both names refer to the same contract.
type Provider = LLM

// ---------------------------------------------------------------- wire types

// createMessageRequest is the JSON body POSTed to Anthropic /v1/messages.
// We always set Stream:true — the whole point of s01 is the streamed reply.
type createMessageRequest struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	Stream    bool      `json:"stream"`
}

// ---------------------------------------------------------- AnthropicProvider

// AnthropicProvider speaks Anthropic's native Messages API and decodes its
// Server-Sent-Events stream into StreamChunks.
type AnthropicProvider struct {
	apiKey  string
	model   string
	baseURL string
	client  *http.Client
}

// NewAnthropicProvider builds a provider. baseURL defaults to the public API
// but is overridable so tests can point at an httptest.Server.
func NewAnthropicProvider(apiKey, model, baseURL string) *AnthropicProvider {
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

// StreamChat POSTs the request and hands the response body to the SSE
// decoder. The HTTP round-trip happens synchronously (so a bad status is
// reported as the error return, before any chunk), then a goroutine pumps
// decoded deltas onto the channel.
func (a *AnthropicProvider) StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error) {
	reqBody := createMessageRequest{
		Model:     a.model,
		MaxTokens: 4096,
		System:    system,
		Messages:  messages,
		Stream:    true,
	}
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
		// Drain + close before surfacing the error so we don't leak the conn.
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("anthropic API %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	out := make(chan StreamChunk)
	go decodeAnthropicSSE(ctx, resp.Body, out)
	return out, nil
}

// decodeAnthropicSSE reads an Anthropic event stream and emits text deltas.
//
// The wire format is a sequence of SSE events. We only care about the data
// lines; each is a JSON object whose `type` tells us what happened:
//
//	content_block_delta + delta.type == "text_delta" → a piece of the reply
//	message_stop                                      → the stream is over
//
// Everything else (message_start, ping, content_block_start/stop,
// message_delta) is skipped — they carry metadata we don't need in s01.
func decodeAnthropicSSE(ctx context.Context, r io.ReadCloser, out chan<- StreamChunk) {
	defer close(out)
	defer r.Close()

	scanner := bufio.NewScanner(r)
	// SSE data lines can be large; give the scanner room beyond the 64KB default.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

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
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				if !emit(ctx, out, StreamChunk{Type: "text", Text: ev.Delta.Text}) {
					return // ctx cancelled
				}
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

// anthropicEvent is the subset of the SSE event JSON we decode.
type anthropicEvent struct {
	Type  string `json:"type"`
	Delta struct {
		Type string `json:"type"` // "text_delta"
		Text string `json:"text"`
	} `json:"delta"`
}

// emit sends a chunk unless ctx is cancelled first. Returns false if the
// caller should stop producing (cancellation). Centralising the select means
// every provider honours context cancellation the same way.
func emit(ctx context.Context, out chan<- StreamChunk, c StreamChunk) bool {
	select {
	case out <- c:
		return true
	case <-ctx.Done():
		return false
	}
}
