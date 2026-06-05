package main

// provider_openai.go — a second concrete Provider that streams from ANY
// OpenAI-compatible Chat Completions endpoint (OpenAI, DeepSeek, Moonshot/
// Kimi, Qwen via DashScope, Groq, OpenRouter, self-hosted vLLM/SGLang, …).
//
// The agent's INTERNAL types stay Anthropic-style (Message, ContentBlock,
// StreamChunk). This provider translates at the wire boundary in both
// directions, so chat.go and every later session stay unchanged regardless
// of which backend is selected — that is the whole point of putting both
// providers behind the one LLM interface (the s02 lesson, previewed here).
//
// Streaming difference vs. Anthropic: OpenAI's SSE frames carry
// `choices[].delta.content` instead of `content_block_delta`, and the stream
// terminates with a literal `data: [DONE]` sentinel rather than a JSON
// message_stop event.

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
	return &OpenAIProvider{
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		client:  &http.Client{Timeout: 120 * time.Second},
	}
}

// StreamChat translates the Anthropic-style request into a Chat Completions
// request, POSTs it with stream:true, and decodes the delta stream.
func (o *OpenAIProvider) StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error) {
	oaiReq := openAIChatRequest{
		Model:    o.model,
		Stream:   true,
		Messages: messagesToOpenAI(system, messages),
	}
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
	Stream   bool            `json:"stream"`
}

type openAIMessage struct {
	Role    string `json:"role"` // "system" | "user" | "assistant"
	Content string `json:"content"`
}

// openAIStreamChunk is the subset of a streamed Chat Completions frame we
// decode. Each frame carries the next slice of text in choices[0].delta.content.
type openAIStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// --------------------------------------------------- translation: out (req)

// messagesToOpenAI flattens our Anthropic-style messages into OpenAI's
// {role, content} shape. The optional system prompt becomes a leading
// {role:"system"} message; each ContentBlock's text is concatenated.
func messagesToOpenAI(system string, messages []Message) []openAIMessage {
	var out []openAIMessage
	if system != "" {
		out = append(out, openAIMessage{Role: "system", Content: system})
	}
	for _, m := range messages {
		var sb strings.Builder
		for _, b := range m.Content {
			if b.Type == "text" {
				sb.WriteString(b.Text)
			}
		}
		out = append(out, openAIMessage{Role: m.Role, Content: sb.String()})
	}
	return out
}

// --------------------------------------------------- decode: in (SSE stream)

// decodeOpenAISSE reads a Chat Completions event stream and emits text
// deltas. Two wire-format quirks vs. Anthropic:
//
//	1. the text lives at choices[0].delta.content (a flat string)
//	2. the stream ends with a literal `data: [DONE]` line, not a JSON event
func decodeOpenAISSE(ctx context.Context, r io.ReadCloser, out chan<- StreamChunk) {
	defer close(out)
	defer r.Close()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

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
		if text := chunk.Choices[0].Delta.Content; text != "" {
			if !emit(ctx, out, StreamChunk{Type: "text", Text: text}) {
				return // ctx cancelled
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		emit(ctx, out, StreamChunk{Type: "error", Err: fmt.Errorf("read stream: %w", err)})
		return
	}
	emit(ctx, out, StreamChunk{Type: "done"})
}

// compile-time assertion: both providers satisfy the LLM contract. This is
// the polymorphism s02 leans on — the loop depends only on the interface.
var (
	_ LLM = (*AnthropicProvider)(nil)
	_ LLM = (*OpenAIProvider)(nil)
)
