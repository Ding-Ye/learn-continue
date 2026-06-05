// Source: core/llm/index.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/llm/index.ts
//   plus    core/llm/llms/Anthropic.ts  and  core/llm/llms/OpenAI.ts  (same SHA)
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// s02's mechanism is *provider polymorphism*: one base contract, many backends,
// chosen at runtime. Upstream expresses it with an abstract class `BaseLLM`
// (core/llm/index.ts L91) that every provider extends. Three things make the
// abstraction work, and all three map straight onto our Go:
//
//   1. a static `providerName` — the key you construct by         (→ our Name())
//   2. base-class methods written ONCE that subclasses inherit    (→ our Complete())
//   3. an abstract `_streamChat` each provider OVERRIDES          (→ our StreamChat())
//
// Anthropic and OpenAI override `_streamChat` with their own wire decoding; the
// caller (s01's chat loop) never knows the difference. Our registry.go's
// constructLLM(name, opts) is the Go analogue of upstream's `LLMClasses` array +
// `llmFromDescription` lookup that picks a class by providerName.

// =====================  core/llm/index.ts  L91-L93  =========================
// The base class. `static providerName` is the string the registry keys on —
// our AnthropicProvider.Name()/OpenAIProvider.Name() return the same constants.
// `static defaultOptions` is per-provider defaults merged into every instance.
export abstract class BaseLLM implements ILLM {
  static providerName: string;
  static defaultOptions: Partial<LLMOptions> | undefined = undefined;

// =====================  core/llm/index.ts  L1118-L1123  =====================
// The PUBLIC entry every feature calls. It's provider-agnostic: it compiles the
// messages, then delegates to the provider-specific `_streamChat` (below). This
// is the method our `StreamChat` mirrors — minus the 250 lines of token
// counting, logging, and tool-override handling we deliberately drop.
  async *streamChat(
    _messages: ChatMessage[],
    signal: AbortSignal,
    options: LLMFullCompletionOptions = {},
    messageOptions?: MessageOption,
  ): AsyncGenerator<ChatMessage, PromptLog> {

// =====================  core/llm/index.ts  L1436-L1466  =====================
// THE LOAD-BEARING PAIR. Two methods defined ONCE on the base class that every
// subclass inherits for free:
//
//   _streamChat  — a DEFAULT: if a provider only knows how to complete (not
//                  chat), wrap each completion chunk as an assistant message.
//                  Providers like Anthropic/OpenAI OVERRIDE this with real chat
//                  decoding; simpler providers fall back to this default.
//   _complete    — collect the whole stream into one string. This is exactly
//                  our Complete() free function: drain StreamChat, concatenate.
//
// The lesson: write the "collect the stream" logic once, not per provider.
  protected async *_streamChat(
    messages: ChatMessage[],
    signal: AbortSignal,
    options: CompletionOptions,
  ): AsyncGenerator<ChatMessage> {
    if (!this.templateMessages) {
      throw new Error(
        "You must either implement templateMessages or _streamChat",
      );
    }

    for await (const chunk of this._streamComplete(
      this.templateMessages(messages),
      signal,
      options,
    )) {
      yield { role: "assistant", content: chunk };
    }
  }

  protected async _complete(
    prompt: string,
    signal: AbortSignal,
    options: CompletionOptions,
  ) {
    let completion = "";              // ← our Go uses strings.Builder for O(n)
    for await (const chunk of this._streamComplete(prompt, signal, options)) {
      completion += chunk;
    }
    return completion;
  }

// =====================  core/llm/llms/Anthropic.ts  L35-L44, L403-L453  =====
// Provider #1 OVERRIDES _streamChat. Note `static providerName = "anthropic"`
// (our Name()) and that it posts to /messages then hands the response to
// handleResponse, which decodes the SSE event stream (content_block_delta /
// input_json_delta / message_stop). Our decodeAnthropicSSE is the same decoder.
class Anthropic extends BaseLLM {
  static providerName = "anthropic";
  static defaultOptions: Partial<LLMOptions> = {
    model: "claude-sonnet-4-6",
    // ...maxTokens, apiBase elided...
  };

  protected async *_streamChat(
    messages: ChatMessage[],
    signal: AbortSignal,
    options: CompletionOptions,
  ): AsyncGenerator<ChatMessage> {
    // ...build headers + body via convertMessages(...) (L425, elided)...
    const response = await this.fetch(new URL("messages", this.apiBase), {
      method: "POST",
      headers,
      body: JSON.stringify(body),
      signal,                        // ← our ctx
    });
    yield* this.handleResponse(response, options.stream); // SSE decode → deltas
  }
}

// =====================  core/llm/llms/OpenAI.ts  L201-L202, L515-L567  ======
// Provider #2 OVERRIDES _streamChat with a DIFFERENT wire format. Same
// interface, different bytes: text arrives at choices[0].delta.content and the
// stream ends with `data: [DONE]` (handled inside streamSse). Our
// decodeOpenAISSE + translateRequestToOpenAI cover both directions.
class OpenAI extends BaseLLM {
  static providerName = "openai";

  protected async *_streamChat(
    messages: ChatMessage[],
    signal: AbortSignal,
    options: CompletionOptions,
  ): AsyncGenerator<ChatMessage> {
    const body = this._convertArgs(options, messages);   // Anthropic-ish → OpenAI
    const response = await this.fetch(this._getEndpoint("chat/completions"), {
      method: "POST",
      headers: this._getHeaders(),
      body: JSON.stringify({ ...body, ...this.extraBodyProperties() }),
      signal,
    });
    for await (const value of streamSse(response)) {
      const chunk = fromChatCompletionChunk(value);      // → normalized delta
      if (chunk) {
        yield chunk;
      }
    }
  }
}

// ---------------------------------------------------------------------------
// READING MAP  (how this excerpt connects to the rest of the curriculum)
// ---------------------------------------------------------------------------
// • Start: core/llm/index.ts `BaseLLM` (L91) — the contract. Our provider.go
//   `LLM` interface is the trimmed-down equivalent.
// • Follow the `static providerName` field (L92) into core/llm/llms/index.ts,
//   where the `LLMClasses` array (L74+) and `llmFromDescription` look up a class
//   by that name. That lookup is exactly our registry.go `constructLLM`.
// • Compare the two `_streamChat` overrides (Anthropic.ts L403, OpenAI.ts L515):
//   same signature, different SSE decoding — the polymorphism s02 is about.
// • Next chapter (s03): `llmFromDescription` is fed by config.yaml, so the
//   provider name comes from a file instead of a CLI flag — the registry stays,
//   the caller changes.
//
// WHAT WE DROPPED (and why):
// • compileChatMessages / countTokens (index.ts L1158) — context-window fitting;
//   orthogonal to the abstraction, big enough for its own topic.
// • the ILLMLogger / interaction telemetry — observability, not the mechanism.
// • images, thinking/reasoning deltas, prompt caching — provider features that
//   ride on the same _streamChat seam but aren't needed to teach polymorphism.
