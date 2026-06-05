package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// drain collects every text delta from a chunk channel into a single string,
// returning the first error chunk (if any) it sees.
func drain(ch <-chan StreamChunk) (string, error) {
	var sb strings.Builder
	for c := range ch {
		switch c.Type {
		case "text":
			sb.WriteString(c.Text)
		case "error":
			return sb.String(), c.Err
		}
	}
	return sb.String(), nil
}

// (5) Anthropic SSE decode: a recorded event stream → ordered text deltas.
// We feed the raw bytes straight to decodeAnthropicSSE via an io.Reader, no
// network. message_start / ping / content_block_start are correctly skipped;
// only text_delta payloads become chunks, ending at message_stop.
func TestDecodeAnthropicSSE(t *testing.T) {
	const sse = `event: message_start
data: {"type":"message_start","message":{"id":"msg_1"}}

event: ping
data: {"type":"ping"}

event: content_block_start
data: {"type":"content_block_start","index":0}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":", world"}}

event: message_stop
data: {"type":"message_stop"}

`
	out := make(chan StreamChunk)
	go decodeAnthropicSSE(context.Background(), io.NopCloser(strings.NewReader(sse)), out)

	got, err := drain(out)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if got != "Hello, world" {
		t.Fatalf("decoded = %q, want %q", got, "Hello, world")
	}
}

// (6) OpenAI delta decode: choices[0].delta.content slices, terminated by the
// literal `data: [DONE]` sentinel.
func TestDecodeOpenAISSE(t *testing.T) {
	const sse = `data: {"choices":[{"delta":{"role":"assistant","content":""}}]}

data: {"choices":[{"delta":{"content":"foo"}}]}

data: {"choices":[{"delta":{"content":"bar"}}]}

data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`
	out := make(chan StreamChunk)
	go decodeOpenAISSE(context.Background(), io.NopCloser(strings.NewReader(sse)), out)

	got, err := drain(out)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if got != "foobar" {
		t.Fatalf("decoded = %q, want %q", got, "foobar")
	}
}

// (7) a non-2xx status is reported as the error return of StreamChat, BEFORE
// any chunk is produced. We stand up a fake server that 401s.
func TestStreamChat_ErrorOnBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid key"}}`)
	}))
	defer srv.Close()

	// Anthropic provider pointed at the fake server.
	a := NewAnthropicProvider("bad-key", "claude-x", srv.URL)
	if _, err := a.StreamChat(context.Background(), "", []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
	}); err == nil {
		t.Fatal("anthropic: expected error on 401, got nil")
	}

	// OpenAI provider against the same server (baseURL has no /v1 suffix here,
	// the handler ignores the path anyway).
	o := NewOpenAIProvider("bad-key", srv.URL, "gpt-x")
	if _, err := o.StreamChat(context.Background(), "", []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
	}); err == nil {
		t.Fatal("openai: expected error on 401, got nil")
	}
}

// (8) a happy-path streaming round-trip through real HTTP (httptest), proving
// StreamChat + the SSE decoder + Chat compose end to end without a live API.
func TestStreamChat_HTTPStreamingRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		frames := []string{
			`data: {"choices":[{"delta":{"content":"strea"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"ming"}}]}` + "\n\n",
			"data: [DONE]\n\n",
		}
		for _, f := range frames {
			_, _ = io.WriteString(w, f)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	o := NewOpenAIProvider("k", srv.URL, "m")
	var sink strings.Builder
	got, err := Chat(context.Background(), o, "sys", "hi", &sink)
	if err != nil {
		t.Fatalf("Chat error: %v", err)
	}
	if got != "streaming" {
		t.Fatalf("assembled = %q, want %q", got, "streaming")
	}
}

// (9) context cancellation stops production and closes the channel. We never
// send the [DONE] sentinel; instead we cancel mid-stream and assert the
// channel drains to closed without hanging.
func TestStreamChat_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan StreamChunk)
	// A reader that would yield many deltas; we cancel after the first.
	body := strings.Repeat(`data: {"choices":[{"delta":{"content":"x"}}]}`+"\n\n", 100)
	go decodeOpenAISSE(ctx, io.NopCloser(strings.NewReader(body)), out)

	<-out      // receive the first delta
	cancel()   // now cancel
	for range out { // must terminate (channel gets closed by the decoder)
	}
}
