---
title: "s01 · Minimum chat loop"
chapter: 1
slug: s01-minimum-chat-loop
est_read_min: 9
---

# s01 · Minimum chat loop

> What this teaches: the single mechanism underneath every Continue feature — a
> streaming chat call. We build an Anthropic-shaped Provider whose `StreamChat`
> yields text chunks, and the smallest loop that prints them. It earns its own
> chapter because *streaming* is the primitive the entire curriculum stands on.

---

## Problem

Continue's chat panel feels alive: you ask a question and the answer types
itself out, word by word, instead of freezing for ten seconds and then dumping a
wall of text. That liveness is not cosmetic — it is the core contract of the
`core/llm` layer, and every other feature (tool calls, inline edits,
autocomplete) is built on top of the same streamed-chunk plumbing.

So before any of that, one question has to be answered cleanly: **how does a
single user message become a stream of assistant text?** Upstream answers it
with a 1500-line `BaseLLM` class and an async generator (`streamChat`) that
`yield`s deltas as the provider's SSE stream is decoded. That is a lot of
surface area for one idea. This chapter isolates the idea: one message in, a
channel of text chunks out, printed as they arrive — nothing else.

## Solution

Model the stream as a Go channel. Upstream's `streamChat` is an
`AsyncGenerator<ChatMessage>` consumed with `for await`; Go has no async
generators, so a `Provider.StreamChat` returns `(<-chan StreamChunk, error)` and
the loop consumes it with `for ... range`. A `context.Context` plays the role of
upstream's `AbortSignal` for cancellation.

Three decisions carry the chapter:

1. **The stream is a channel of typed chunks**, not a callback and not a giant
   string. `StreamChunk{Type: "text"|"done"|"error"}` lets the consumer react to
   each event; closing the channel means "stream over".
2. **Providers decode their own wire format behind one interface.** Anthropic's
   SSE (`content_block_delta`) and OpenAI's SSE (`choices[].delta.content`,
   ending in `data: [DONE]`) look different on the wire but both emit the same
   `StreamChunk`. The loop never learns which backend it's talking to — the
   polymorphism s02 leans on.
3. **The HTTP round-trip is synchronous; the body is streamed.** A bad status is
   returned as an `error` *before* any chunk, so callers can fail fast; only the
   2xx body is handed to a goroutine that pumps deltas onto the channel.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  user prompt                                                   │
│      │                                                         │
│      ▼                                                         │
│  Chat() ──StreamChat(ctx,system,msgs)──▶ Provider             │
│      │                                      │ POST + stream    │
│      │                                      ▼                  │
│      │                                  SSE bytes              │
│      │                                      │ decode           │
│      ◀───── <-chan StreamChunk ─────────────┘                 │
│      │   {text}{text}{text}…{done}                            │
│      ▼                                                         │
│  print delta  +  strings.Builder.WriteString  ──▶ full reply  │
└──────────────────────────────────────────────────────────────┘
```

The core loop (excerpt from [`agents/s01-minimum-chat-loop/chat.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/llm/index.ts)):

```go
func Chat(ctx context.Context, p Provider, system, userPrompt string, w io.Writer) (string, error) {
	messages := []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: userPrompt}}},
	}

	stream, err := p.StreamChat(ctx, system, messages)
	if err != nil {
		return "", fmt.Errorf("start stream: %w", err)
	}

	// Assemble with a strings.Builder, not `+=`: concatenation in a loop is
	// O(n²); a builder is O(n). Upstream pushes onto an array and join()s once.
	var assembled strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			assembled.WriteString(chunk.Text)
			fmt.Fprint(w, chunk.Text) // echo the delta the moment it arrives
		case "error":
			return assembled.String(), chunk.Err
		case "done":
			// terminal marker; the channel closes right after
		}
	}

	if err := ctx.Err(); err != nil {
		return assembled.String(), err // cancelled mid-stream
	}
	return assembled.String(), nil
}
```

**Four non-obvious points**:

1. **`range` over the channel is the whole loop.** When the producer goroutine
   closes the channel, `range` exits — there is no separate "is it done?" flag to
   manage. The `"done"` chunk is a courtesy marker; closing is what ends it.
2. **Errors travel *in-band* as a chunk.** A mid-stream read failure becomes
   `StreamChunk{Type:"error"}` rather than a second return value, so the consumer
   handles success and failure in one `switch` and keeps the partial text.
3. **`strings.Builder`, not `s += chunk`.** This mirrors upstream's explicit
   O(n²)→O(n) note: accumulate into a buffer, materialize once.
4. **Cancellation is checked after the loop.** If `ctx` is cancelled, the
   producer stops and closes the channel; `ctx.Err()` then lets `Chat` report an
   aborted reply distinctly from a complete one.

## What Changed

s01 is the first chapter — there is no previous session to diff against. This is
the baseline every later chapter mutates. The core types it establishes:

```go
// The conversation turn + its tagged-union content blocks (Anthropic wire shape).
type Message struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
}
type ContentBlock struct {
	Type string `json:"type"` // "text" (s06 lights up tool_use / tool_result)
	Text string `json:"text,omitempty"`
	// ... id / name / input / tool_use_id / content for later sessions
}

// One streamed delta — the unit on the channel.
type StreamChunk struct {
	Type string `json:"type"` // "text" | "done" | "error"
	Text string `json:"text,omitempty"`
	Err  error  `json:"-"`
}

// The pluggable backend contract (Go analogue of AsyncGenerator + AbortSignal).
type LLM interface {
	StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error)
}
```

s02 keeps these verbatim and adds a growing message history plus a `FakeProvider`;
s06 fills in the `tool_use` / `tool_result` block variants.

## Try It

```bash
cd agents/s01-minimum-chat-loop

# Pick a provider and export its key. Anthropic is the default.
export ANTHROPIC_API_KEY=sk-ant-...
go run . "explain a goroutine in one sentence"

# Any OpenAI-compatible backend via -provider (deepseek/moonshot/qwen/groq/...):
export DEEPSEEK_API_KEY=sk-...
go run . -provider deepseek "say hello"

# Offline, no API key needed — the deterministic guarantee lives in the tests:
GOWORK=off go test -v ./...
```

Expected output shape:

```
$ go run . "explain a goroutine in one sentence"
A goroutine is a lightweight thread managed by the Go runtime that lets you
run a function concurrently with the rest of your program.

# (the text streams in progressively, then one trailing newline; exit 0)
# go test → PASS, all tests offline via fakeProvider + httptest
```

## Upstream Source Reading

In Continue, the equivalent mechanism is `BaseLLM.streamChat` in
`core/llm/index.ts`. It does far more than we do — message compilation, token
budgeting, prompt logging, OpenAI-adapter routing — but the heart is the same:
drive a provider generator, accumulate into arrays, and `yield` each delta. Our
`for chunk := range stream` is the Go transcription of its `for await ... yield`.

```upstream:core/llm/index.ts#L1188-L1210
    // Performance optimization: Use arrays instead of string concatenation.
    // String concatenation in loops creates new string objects for each operation,
    // which is O(n²) for n chunks. Arrays with push() are O(1) per operation,
    // making the total O(n). We join() only once at the end.
    const thinking: string[] = [];
    const completion: string[] = [];          // ← our strings.Builder
    let usage: Usage | undefined = undefined;
    let citations: null | string[] = null;

    try {
      if (this.templateMessages) {
        for await (const chunk of this._streamComplete(   // ← provider generator
          prompt,
          signal,                                          // ← our ctx
          completionOptions,
        )) {
          completion.push(chunk);                          // ← accumulate
          interaction?.logItem({ kind: "chunk", chunk });  // (logging; omitted in s01)
          yield { role: "assistant", content: chunk };     // ← our `out <- chunk`
        }
      } else {
        // chat path: openAIAdapterStream(...) | this._streamChat(...)  (L1253-L1288)
```

**Reading notes**:

- **AsyncGenerator vs. channel**: upstream yields with `yield`; we send on a
  channel. `for await` ↔ `for ... range`; the generator returning ↔ closing the
  channel.
- **`AbortSignal` vs. `context.Context`**: the `signal` threaded into
  `_streamComplete` is exactly our `ctx` — the one cancellation handle the whole
  stream honours.
- **Array accumulation vs. `strings.Builder`**: upstream's explicit O(n²)→O(n)
  comment is the reason `chat.go` uses a builder instead of `+=`.
- **What we dropped**: token budgeting (`compileChatMessages`), prompt logging
  (`interaction.logItem`), and the templateMessages/OpenAI-adapter branching.
  None of it is needed to teach the streaming primitive; s02–s03 reintroduce the
  provider routing and config layers.
- **Correct-but-imperfect on purpose**: we treat a stream that ends without an
  explicit `message_stop`/`[DONE]` as a successful completion, where upstream is
  stricter. That keeps s01 robust against trivial fixtures.

**Read further**: start at `core/llm/index.ts` → `BaseLLM.streamChat` (L1118),
follow `_streamChat` into `core/llm/llms/Anthropic.ts` (`handleResponse`, L265),
then read `core/llm/streamChat.ts` → `llmStreamChat` (L11), the consumer that
forwards each delta to the IDE. That trace is the real-source map for s01 → s02.

---

**Next**: s02 evolves this chapter's single inline provider into a real
*provider abstraction* — multiple backends behind the `LLM` interface plus an
offline `FakeProvider`, with the chat loop unchanged.
