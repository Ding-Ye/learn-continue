package main

// provider_test.go — offline tests for the provider abstraction. No network:
// the streaming tests spin up httptest servers that replay recorded SSE.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// (1) Anthropic request encoding: the body POSTed to /v1/messages must carry
// the model, the system prompt, the messages, the tool schema, and stream:true.
func TestEncodeAnthropicRequest(t *testing.T) {
	tools := []ToolSchema{{
		Name:        "read_file",
		Description: "read a file",
		InputSchema: map[string]interface{}{"type": "object"},
	}}
	msgs := []Message{{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}}}

	req := encodeAnthropicRequest("claude-x", "be terse", msgs, tools)
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if got["model"] != "claude-x" {
		t.Errorf("model = %v, want claude-x", got["model"])
	}
	if got["system"] != "be terse" {
		t.Errorf("system = %v, want 'be terse'", got["system"])
	}
	if got["stream"] != true {
		t.Errorf("stream = %v, want true", got["stream"])
	}
	gotTools, ok := got["tools"].([]interface{})
	if !ok || len(gotTools) != 1 {
		t.Fatalf("tools = %v, want one entry", got["tools"])
	}
	if name := gotTools[0].(map[string]interface{})["name"]; name != "read_file" {
		t.Errorf("tool name = %v, want read_file", name)
	}
}

// (2) OpenAI translation: an Anthropic-style request (system + user text +
// assistant tool_use + user tool_result + a tool schema) must become the right
// OpenAI Chat Completions shape — system message, user message, assistant
// message with tool_calls, a {role:"tool"} message, and a wrapped function tool.
func TestTranslateRequestToOpenAI(t *testing.T) {
	msgs := []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: "list files"}}},
		{Role: "assistant", Content: []ContentBlock{{
			Type: "tool_use", ID: "call_1", Name: "ls",
			Input: map[string]interface{}{"path": "."},
		}}},
		{Role: "user", Content: []ContentBlock{{
			Type: "tool_result", ToolUseID: "call_1", ToolContent: "main.go",
		}}},
	}
	tools := []ToolSchema{{Name: "ls", Description: "list", InputSchema: map[string]interface{}{"type": "object"}}}

	out := translateRequestToOpenAI("gpt-x", "sys", msgs, tools)

	if out.Model != "gpt-x" || !out.Stream {
		t.Fatalf("model/stream = %q/%v", out.Model, out.Stream)
	}
	// system, user, assistant(tool_calls), tool
	if len(out.Messages) != 4 {
		t.Fatalf("messages = %d, want 4: %+v", len(out.Messages), out.Messages)
	}
	if out.Messages[0].Role != "system" || out.Messages[0].Content != "sys" {
		t.Errorf("msg[0] = %+v, want system/sys", out.Messages[0])
	}
	if out.Messages[1].Role != "user" || out.Messages[1].Content != "list files" {
		t.Errorf("msg[1] = %+v, want user/list files", out.Messages[1])
	}
	asst := out.Messages[2]
	if asst.Role != "assistant" || len(asst.ToolCalls) != 1 {
		t.Fatalf("msg[2] = %+v, want assistant with one tool_call", asst)
	}
	if asst.ToolCalls[0].ID != "call_1" || asst.ToolCalls[0].Function.Name != "ls" {
		t.Errorf("tool_call = %+v, want id call_1 name ls", asst.ToolCalls[0])
	}
	if !strings.Contains(asst.ToolCalls[0].Function.Arguments, `"path":"."`) {
		t.Errorf("tool args = %q, want path=.", asst.ToolCalls[0].Function.Arguments)
	}
	toolMsg := out.Messages[3]
	if toolMsg.Role != "tool" || toolMsg.ToolCallID != "call_1" || toolMsg.Content != "main.go" {
		t.Errorf("msg[3] = %+v, want tool/call_1/main.go", toolMsg)
	}
	if len(out.Tools) != 1 || out.Tools[0].Function.Name != "ls" {
		t.Errorf("tools = %+v, want one function named ls", out.Tools)
	}
}

// (3) The registry constructs the right concrete provider by name, returns it
// as the LLM interface, and reports the matching Name().
func TestRegistryConstructsByName(t *testing.T) {
	cases := []struct {
		name     string
		wantName string
		wantType interface{}
	}{
		{"anthropic", "anthropic", (*AnthropicProvider)(nil)},
		{"openai", "openai", (*OpenAIProvider)(nil)},
	}
	for _, tc := range cases {
		p, err := constructLLM(tc.name, LLMOptions{APIKey: "k", Model: "m"})
		if err != nil {
			t.Fatalf("constructLLM(%q): %v", tc.name, err)
		}
		if p.Name() != tc.wantName {
			t.Errorf("Name() = %q, want %q", p.Name(), tc.wantName)
		}
		switch tc.name {
		case "anthropic":
			if _, ok := p.(*AnthropicProvider); !ok {
				t.Errorf("constructLLM(%q) gave %T, want *AnthropicProvider", tc.name, p)
			}
		case "openai":
			if _, ok := p.(*OpenAIProvider); !ok {
				t.Errorf("constructLLM(%q) gave %T, want *OpenAIProvider", tc.name, p)
			}
		}
	}
}

// (4) An unknown provider name is a clean error, not a panic, and the error
// names the registered providers to aid debugging.
func TestUnknownProviderError(t *testing.T) {
	p, err := constructLLM("does-not-exist", LLMOptions{})
	if err == nil {
		t.Fatal("expected an error for an unknown provider, got nil")
	}
	if p != nil {
		t.Errorf("expected nil LLM on error, got %T", p)
	}
	if !strings.Contains(err.Error(), "anthropic") || !strings.Contains(err.Error(), "openai") {
		t.Errorf("error %q should list registered providers", err.Error())
	}
}

// (5) End-to-end stream assembly: both providers, fed recorded SSE from an
// httptest server, must decode into the same assembled text via Complete. This
// is the polymorphism proof — identical caller code, two wire formats.
func TestStreamAssembledBothProviders(t *testing.T) {
	anthropicSSE := strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start"}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}`,
		``,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":", world"}}`,
		``,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")

	openaiSSE := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"Hello"}}]}`,
		``,
		`data: {"choices":[{"delta":{"content":", world"}}]}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	anthropicSrv := sseServer(t, anthropicSSE)
	defer anthropicSrv.Close()
	openaiSrv := sseServer(t, openaiSSE)
	defer openaiSrv.Close()

	providers := map[string]LLM{
		"anthropic": NewAnthropicProvider("k", "m", anthropicSrv.URL),
		"openai":    NewOpenAIProvider("k", openaiSrv.URL, "m"),
	}
	for name, p := range providers {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		got, err := p.Complete(ctx, "", []Message{
			{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
		})
		cancel()
		if err != nil {
			t.Fatalf("%s Complete: %v", name, err)
		}
		if got != "Hello, world" {
			t.Errorf("%s assembled = %q, want %q", name, got, "Hello, world")
		}
	}
}

// (6) Tool-call assembly: an Anthropic stream that emits a tool_use block
// (start → input_json_delta fragments → stop) must surface exactly one tool_use
// chunk with the name and parsed arguments.
func TestStreamAssemblesToolUse(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"content_block_start","content_block":{"type":"tool_use","id":"call_9","name":"read_file"}}`,
		``,
		`data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
		``,
		`data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"\"go.mod\"}"}}`,
		``,
		`data: {"type":"content_block_stop"}`,
		``,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")
	srv := sseServer(t, sse)
	defer srv.Close()

	p := NewAnthropicProvider("k", "m", srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := p.StreamChat(ctx, "", []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: "read it"}}},
	}, []ToolSchema{{Name: "read_file"}})
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}

	var tools []*ContentBlock
	for chunk := range stream {
		if chunk.Type == "tool_use" {
			tools = append(tools, chunk.ToolUse)
		}
	}
	if len(tools) != 1 {
		t.Fatalf("got %d tool_use chunks, want 1", len(tools))
	}
	if tools[0].Name != "read_file" {
		t.Errorf("tool name = %q, want read_file", tools[0].Name)
	}
	if tools[0].Input["path"] != "go.mod" {
		t.Errorf("tool input path = %v, want go.mod", tools[0].Input["path"])
	}
}

// sseServer returns an httptest server that replays the given SSE body for any
// request. It lets the streaming tests run fully offline.
func sseServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
}
