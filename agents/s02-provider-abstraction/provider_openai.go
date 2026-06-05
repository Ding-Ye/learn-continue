package main

// provider_openai.go — a SECOND concrete LLM behind the SAME interface.
//
// This is the heart of the s02 lesson: AnthropicProvider and OpenAIProvider
// implement the identical `LLM` contract (provider.go), so the chat loop and
// the registry never learn which backend they're talking to. Upstream gets the
// same polymorphism by having both Anthropic and OpenAI extend BaseLLM
// (core/llm/llms/Anthropic.ts L35, OpenAI.ts L201) and overriding `_streamChat`.
//
// OpenAIProvider works with ANY OpenAI-compatible Chat Completions API: OpenAI
// itself, DeepSeek, Moonshot/Kimi, Qwen via DashScope, Groq, OpenRouter,
// self-hosted vLLM/SGLang, etc. The agent's INTERNAL types stay Anthropic-style
// (Message, ContentBlock, StreamChunk); this provider translates at the wire
// boundary in BOTH directions so no other file changes regardless of backend.
//
// Streaming differences vs. Anthropic:
//   - text lives at choices[0].delta.content (a flat string), not content_block_delta
//   - tool calls stream as choices[0].delta.tool_calls fragments (id + name on
//     the first frame, JSON arguments accumulated across frames)
//   - the stream terminates with a literal `data: [DONE]` sentinel, not a JSON
//     message_stop event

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

// OpenAIProvider implements the same LLM interface as AnthropicProvider.
type OpenAIProvider struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

// NewOpenAIProvider builds a provider against the given base URL. Common
// values: https://api.openai.com/v1, https://api.deepseek.com/v1,
// https://api.moonshot.cn/v1, https://api.groq.com/openai/v1,
// https://openrouter.ai/api/v1, http://localhost:8000/v1.
func NewOpenAIProvider(apiKey, baseURL, model string) *OpenAIProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if model == "" {
		model = "gpt-4o-mini"
	}
	return &OpenAIProvider{
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		client:  &http.Client{Timeout: 120 * time.Second},
	}
}

// Name reports the provider id — upstream's static providerName (OpenAI.ts
// L202). The registry maps "openai" to NewOpenAIProvider.
func (o *OpenAIProvider) Name() string { return "openai" }

// Complete delegates to the shared collector, identical to AnthropicProvider —
// proof the convenience method is written once for all providers.
func (o *OpenAIProvider) Complete(ctx context.Context, system string, messages []Message) (string, error) {
	return Complete(ctx, o, system, messages)
}

// StreamChat translates the Anthropic-style request into a Chat Completions
// request, POSTs it with stream:true, and decodes the delta stream.
func (o *OpenAIProvider) StreamChat(ctx context.Context, system string, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error) {
	oaiReq := translateRequestToOpenAI(o.model, system, messages, tools)
	body, err := json.Marshal(oaiReq)
	if err != nil {
		return nil, fmt.Errorf("encode openai request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		o.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("openai-compat API %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	out := make(chan StreamChunk)
	go decodeOpenAISSE(ctx, resp.Body, out)
	return out, nil
}

// ---------------------------------------------------------------- wire types

type openAIChatRequest struct {
	Model    string          `json:"model"`
	Messages []openAIMessage `json:"messages"`
	Tools    []openAITool    `json:"tools,omitempty"`
	Stream   bool            `json:"stream"`
}

type openAIMessage struct {
	Role       string           `json:"role"` // "system" | "user" | "assistant" | "tool"
	Content    interface{}      `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"` // only for role="tool"
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"` // "function"
	Function openAIToolCallFunc `json:"function"`
}

type openAIToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON-encoded string
}

type openAITool struct {
	Type     string        `json:"type"` // "function"
	Function openAIToolDef `json:"function"`
}

type openAIToolDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// --------------------------------------------------- translation: out (req)

// translateRequestToOpenAI converts our Anthropic-style request into an OpenAI
// Chat Completions request: the system prompt becomes a {role:"system"}
// message, each Anthropic message expands into 1+ OpenAI messages (assistant
// tool_use → tool_calls; user tool_result → a {role:"tool"} message), and tool
// schemas get wrapped under {type:"function", function:{…}}. This is the
// inverse of Anthropic.ts convertMessages (L214) plus convertToolToAnthropicTool
// (L46), done at the boundary so internal types stay Anthropic-shaped.
func translateRequestToOpenAI(model, system string, messages []Message, tools []ToolSchema) openAIChatRequest {
	out := openAIChatRequest{Model: model, Stream: true}
	if system != "" {
		out.Messages = append(out.Messages, openAIMessage{Role: "system", Content: system})
	}
	for _, m := range messages {
		out.Messages = append(out.Messages, anthropicMessageToOpenAI(m)...)
	}
	for _, t := range tools {
		out.Tools = append(out.Tools, openAITool{
			Type: "function",
			Function: openAIToolDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}
	return out
}

// anthropicMessageToOpenAI handles the four cases — a single Anthropic user
// message can hold BOTH text and tool_result, so we may emit a user message
// followed by N tool messages.
func anthropicMessageToOpenAI(m Message) []openAIMessage {
	var out []openAIMessage
	switch m.Role {
	case "user", "tool":
		var texts []string
		var tools []openAIMessage
		for _, b := range m.Content {
			switch b.Type {
			case "text":
				if b.Text != "" {
					texts = append(texts, b.Text)
				}
			case "tool_result":
				tools = append(tools, openAIMessage{
					Role:       "tool",
					ToolCallID: b.ToolUseID,
					Content:    stringifyToolResult(b.ToolContent),
				})
			}
		}
		if len(texts) > 0 {
			out = append(out, openAIMessage{Role: "user", Content: strings.Join(texts, "\n")})
		}
		out = append(out, tools...)

	case "assistant":
		var texts []string
		var calls []openAIToolCall
		for _, b := range m.Content {
			switch b.Type {
			case "text":
				if b.Text != "" {
					texts = append(texts, b.Text)
				}
			case "tool_use":
				args, _ := json.Marshal(b.Input)
				calls = append(calls, openAIToolCall{
					ID:   b.ID,
					Type: "function",
					Function: openAIToolCallFunc{
						Name:      b.Name,
						Arguments: string(args),
					},
				})
			}
		}
		msg := openAIMessage{Role: "assistant"}
		if len(texts) > 0 {
			msg.Content = strings.Join(texts, "\n")
		}
		if len(calls) > 0 {
			msg.ToolCalls = calls
		}
		out = append(out, msg)
	}
	return out
}

func stringifyToolResult(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	if data, err := json.Marshal(v); err == nil {
		return string(data)
	}
	return fmt.Sprintf("%v", v)
}

// --------------------------------------------------- decode: in (SSE stream)

// openAIStreamChunk is the subset of a streamed Chat Completions frame we
// decode. Text lives at choices[0].delta.content; tool calls arrive as
// delta.tool_calls fragments keyed by Index (id + name on the first fragment,
// arguments accumulated across fragments).
type openAIStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// decodeOpenAISSE reads a Chat Completions event stream and emits chunks. Two
// wire-format quirks vs. Anthropic: text is a flat string at
// choices[0].delta.content, and the stream ends with a literal `data: [DONE]`
// line rather than a JSON event. Tool-call fragments are accumulated by index
// and flushed when the stream ends.
func decodeOpenAISSE(ctx context.Context, r io.ReadCloser, out chan<- StreamChunk) {
	defer close(out)
	defer r.Close()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	// Accumulate streamed tool calls by their index across frames.
	toolAcc := map[int]*ContentBlock{}
	var toolOrder []int
	rawArgs := map[int]*strings.Builder{}

	flushTools := func() bool {
		for _, idx := range toolOrder {
			tc := toolAcc[idx]
			input := map[string]interface{}{}
			if s := rawArgs[idx].String(); strings.TrimSpace(s) != "" {
				_ = json.Unmarshal([]byte(s), &input)
			}
			tc.Input = input
			if !emit(ctx, out, StreamChunk{Type: "tool_use", ToolUse: tc}) {
				return false
			}
		}
		return true
	}

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			if !flushTools() {
				return
			}
			emit(ctx, out, StreamChunk{Type: "done"})
			return
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue // tolerate keep-alives / unknown frames
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta
		if delta.Content != "" {
			if !emit(ctx, out, StreamChunk{Type: "text", Text: delta.Content}) {
				return
			}
		}
		for _, tc := range delta.ToolCalls {
			acc, ok := toolAcc[tc.Index]
			if !ok {
				acc = &ContentBlock{Type: "tool_use"}
				toolAcc[tc.Index] = acc
				rawArgs[tc.Index] = &strings.Builder{}
				toolOrder = append(toolOrder, tc.Index)
			}
			if tc.ID != "" {
				acc.ID = tc.ID
			}
			if tc.Function.Name != "" {
				acc.Name = tc.Function.Name
			}
			rawArgs[tc.Index].WriteString(tc.Function.Arguments)
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		emit(ctx, out, StreamChunk{Type: "error", Err: fmt.Errorf("read stream: %w", err)})
		return
	}
	if !flushTools() {
		return
	}
	emit(ctx, out, StreamChunk{Type: "done"})
}

// compile-time assertion: OpenAIProvider satisfies the LLM contract too. Both
// `var _ LLM` lines together are the polymorphism the registry depends on.
var _ LLM = (*OpenAIProvider)(nil)
