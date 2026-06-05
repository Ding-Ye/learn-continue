package main

// chat.go — the minimum chat loop.
//
// This is the smallest thing that deserves the name "chat": take a system
// prompt + one user message, stream the assistant's reply from a Provider,
// print each delta as it arrives, and assemble the full text. It is the Go
// mirror of upstream's `BaseLLM.streamChat` consumer loop
// (core/llm/index.ts L1275-1287): `for await (const chunk of _streamChat(...))
// yield ...`. We replace `for await` with a `for ... range` over a channel.

import (
	"context"
	"fmt"
	"io"
	"strings"
)

// Chat sends one user prompt (plus an optional system prompt) to the
// provider, streams the reply to `w` token-by-token, and returns the fully
// assembled assistant text.
//
// WHY stream instead of waiting for the whole reply?
//
//  1. Latency you can feel: the first token shows up in ~hundreds of ms;
//     a full long answer can take many seconds. Printing deltas as they
//     arrive is the difference between "frozen" and "alive".
//  2. Cancellation: a streamed call can be aborted mid-flight (ctx) without
//     having paid for the whole completion. Upstream threads an AbortSignal
//     through for exactly this; our ctx does the same job.
//  3. Composability: every downstream feature (tool calling in s06, diff
//     apply in s09) consumes the SAME stream of chunks. Getting the stream
//     primitive right once pays off for the whole curriculum.
func Chat(ctx context.Context, p Provider, system, userPrompt string, w io.Writer) (string, error) {
	// One user turn. (s02+ keeps a growing history here; s01 stays single-turn
	// to isolate the streaming mechanism.)
	messages := []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: userPrompt}}},
	}

	stream, err := p.StreamChat(ctx, system, messages)
	if err != nil {
		return "", fmt.Errorf("start stream: %w", err)
	}

	// Assemble with a strings.Builder, not `+=`: string concatenation in a
	// loop is O(n²); a builder is O(n). Upstream pushes onto an array and
	// join()s once for the same reason (index.ts L1188-1193).
	var assembled strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			assembled.WriteString(chunk.Text)
			// Echo the delta immediately — this is the "streaming" the user sees.
			fmt.Fprint(w, chunk.Text)
		case "error":
			return assembled.String(), chunk.Err
		case "done":
			// Terminal marker; the channel will close right after.
		}
	}

	// If ctx was cancelled, the producer stopped and closed the channel; report
	// it so the caller can distinguish a complete reply from an aborted one.
	if err := ctx.Err(); err != nil {
		return assembled.String(), err
	}
	return assembled.String(), nil
}
