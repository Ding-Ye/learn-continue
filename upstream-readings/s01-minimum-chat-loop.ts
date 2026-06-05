// Source: core/llm/index.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/llm/index.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// `BaseLLM.streamChat` is the public entry point every Continue feature calls
// to talk to a model. It is an *async generator*: it compiles the messages,
// drives a provider-specific `_streamChat` (or `_streamComplete`) generator,
// processes each chunk, and `yield`s a normalized ChatMessage delta to its
// caller. The caller (`core/llm/streamChat.ts` → the IDE) consumes those
// deltas with `for await` and paints them on screen as they arrive.
//
// Our Go s01 maps this onto a channel: StreamChat returns `<-chan StreamChunk`
// and Chat() ranges over it. `for await (... ) yield x`  ≈  `for c := range ch`.

// =====================  core/llm/index.ts  L1118-L1123  =====================
// The signature. Note the AbortSignal (our ctx) and that the return type is an
// AsyncGenerator yielding ChatMessage deltas and finally a PromptLog.
async *streamChat(
  _messages: ChatMessage[],
  signal: AbortSignal,
  options: LLMFullCompletionOptions = {},
  messageOptions?: MessageOption,
): AsyncGenerator<ChatMessage, PromptLog> {

// =====================  core/llm/index.ts  L1188-L1210  =====================
    // Performance optimization: Use arrays instead of string concatenation.
    // String concatenation in loops creates new string objects for each operation,
    // which is O(n²) for n chunks. Arrays with push() are O(1) per operation,
    // making the total O(n). We join() only once at the end.
    //   ↑ We copy this exact reasoning: chat.go assembles with strings.Builder,
    //     not `s += chunk`.
    const thinking: string[] = [];
    const completion: string[] = [];
    let usage: Usage | undefined = undefined;
    let citations: null | string[] = null;

    try {
      if (this.templateMessages) {
        // Text-completion path: drive _streamComplete and re-wrap each string
        // chunk as an assistant ChatMessage before yielding it onward.
        for await (const chunk of this._streamComplete(
          prompt,
          signal,
          completionOptions,
        )) {
          completion.push(chunk);          // accumulate (for the final log)
          interaction?.logItem({           // observability — omitted in s01
            kind: "chunk",
            chunk: chunk,
          });
          yield { role: "assistant", content: chunk };  // <-- the stream delta
        }
      } else {
        // ... chat path: shouldUseOpenAIAdapter ? openAIAdapterStream(...)
        //     : this._streamChat(messages, signal, completionOptions)
        //     each yields chunks that processChatChunk() normalizes, then
        //     `yield result.chunk;`  (same shape as above) — see L1253-L1288.
      }
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/llm/index.ts  → BaseLLM.streamChat  (L1118)   — this entry point.
//      • where the messages get compiled (compileChatMessages, L1158)
//      • the two yield loops: _streamComplete (L1199) and the chat branch (L1275)
// 2. core/llm/index.ts  → _streamChat / processChatChunk (L1253-L1288)
//      — how a raw provider chunk becomes a normalized ChatMessage delta.
// 3. core/llm/streamChat.ts → llmStreamChat (L11)
//      — the CONSUMER: `for await (const chunk of model.streamChat(...))` that
//        forwards each delta over the Core↔IDE protocol. This is the loop our
//        Chat() function plays the role of.
// 4. core/llm/llms/Anthropic.ts → _streamChat / handleResponse (L265, L403)
//      — the concrete SSE decode we re-implement in provider.go (s02 expands it).
//
// That trace is the real-source map for s01 → s02 (provider abstraction).
