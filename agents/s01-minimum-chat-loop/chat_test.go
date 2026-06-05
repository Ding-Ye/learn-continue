package main

import (
	"context"
	"strings"
	"testing"
)

// fakeProvider is an offline LLM: it replays a fixed list of chunks onto the
// channel. No network, fully deterministic — exactly the seam the dossier
// calls for so `go test` passes without API keys. (s02 promotes this idea to
// a first-class FakeProvider used across the suite.)
type fakeProvider struct {
	chunks     []StreamChunk
	gotSystem  string
	gotMessage string
}

func (f *fakeProvider) StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error) {
	f.gotSystem = system
	if len(messages) > 0 && len(messages[0].Content) > 0 {
		f.gotMessage = messages[0].Content[0].Text
	}
	out := make(chan StreamChunk)
	go func() {
		defer close(out)
		for _, c := range f.chunks {
			select {
			case out <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// (1) the stream of text deltas is assembled into the full reply, in order.
func TestChat_AssemblesStreamIntoText(t *testing.T) {
	p := &fakeProvider{chunks: []StreamChunk{
		{Type: "text", Text: "Hello"},
		{Type: "text", Text: ", "},
		{Type: "text", Text: "world!"},
		{Type: "done"},
	}}
	var sink strings.Builder
	got, err := Chat(context.Background(), p, "", "hi", &sink)
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if got != "Hello, world!" {
		t.Fatalf("assembled = %q, want %q", got, "Hello, world!")
	}
	// The same text must also have been streamed to the writer as it arrived.
	if sink.String() != "Hello, world!" {
		t.Fatalf("streamed-to-writer = %q, want %q", sink.String(), "Hello, world!")
	}
}

// (2) the chat loop returns the assembled reply to its caller.
func TestChat_ReturnsReply(t *testing.T) {
	p := &fakeProvider{chunks: []StreamChunk{
		{Type: "text", Text: "42"},
		{Type: "done"},
	}}
	got, err := Chat(context.Background(), p, "", "what is 6*7?", nil2writer())
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if got != "42" {
		t.Fatalf("reply = %q, want %q", got, "42")
	}
}

// (3) the system prompt and user message are forwarded to the provider.
func TestChat_SystemPromptIncluded(t *testing.T) {
	p := &fakeProvider{chunks: []StreamChunk{{Type: "done"}}}
	const sys = "You are a pirate."
	const user = "say hi"
	if _, err := Chat(context.Background(), p, sys, user, nil2writer()); err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if p.gotSystem != sys {
		t.Fatalf("provider saw system = %q, want %q", p.gotSystem, sys)
	}
	if p.gotMessage != user {
		t.Fatalf("provider saw user message = %q, want %q", p.gotMessage, user)
	}
}

// (4) a chunk carrying an error is surfaced from Chat (partial text kept).
func TestChat_ErrorChunkSurfaced(t *testing.T) {
	wantErr := context.DeadlineExceeded // any sentinel error
	p := &fakeProvider{chunks: []StreamChunk{
		{Type: "text", Text: "partial"},
		{Type: "error", Err: wantErr},
	}}
	got, err := Chat(context.Background(), p, "", "x", nil2writer())
	if err != wantErr {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if got != "partial" {
		t.Fatalf("partial text lost: got %q", got)
	}
}

// nil2writer returns a throwaway io.Writer for tests that don't inspect output.
func nil2writer() *strings.Builder { return &strings.Builder{} }
