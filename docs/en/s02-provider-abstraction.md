---
title: "s02 · Provider abstraction"
chapter: 2
slug: s02-provider-abstraction
est_read_min: 12
---

# s02 · Provider abstraction

> What this teaches: the mechanism that lets Continue talk to 80+ different
> models with one chat loop — **provider polymorphism**. We define one `LLM`
> interface, give it two concrete implementations (Anthropic native + any
> OpenAI-compatible endpoint), and add a `constructLLM(name, opts)` registry so
> a provider is chosen by a *string*. It earns its own chapter because every
> later feature — config, tools, autocomplete, edit — is written against this
> one interface, not against any specific backend.

---

## Problem

s01 proved a single user message can become a streamed reply. But it cheated in
one place: the CLI hand-picked the backend with a `switch *provider`, and the
chat loop happened to call whichever concrete provider that switch built. That
works for two providers and falls apart for eighty.

The real question s02 answers is: **how do you swap Anthropic for OpenAI — or
DeepSeek, or a local vLLM — without editing the chat loop, the tool executor,
the autocomplete engine, or anything downstream?** Upstream's answer is a
1500-line `BaseLLM` abstract class that every provider extends, plus a registry
(`LLMClasses` + `llmFromDescription`) that instantiates one by name from config.
That is a lot of surface area for one idea. This chapter isolates the idea: one
interface, two implementations behind it, and a map from name to constructor.

## Solution

Depend on an interface; construct by name. Three decisions carry the chapter:

1. **One `LLM` interface every backend satisfies.** `StreamChat` (the streaming
   primitive from s01, now with a `tools` argument), `Complete` (the
   non-streaming convenience), and `Name` (the provider id). Upstream's
   `BaseLLM` is the same contract expressed as an abstract class; Go prefers a
   small interface.
2. **Write shared behaviour once, not per provider.** `Complete` is a *free
   function* that drains `StreamChat` and concatenates — every provider's
   `Complete` method delegates to it. This mirrors upstream's
   `BaseLLM._complete`, which loops over `_streamComplete` once for all
   subclasses. Providers only ever implement the streaming method; everything
   derived comes for free.
3. **A registry maps name → constructor.** `constructLLM("openai", opts)`
   returns an `LLM`. Adding a provider is registering one map entry, never
   editing a `switch` at every call site (open/closed). An unknown name is a
   typed error, not a panic — a typo in config must not crash the assistant.

The wire formats still differ — Anthropic's SSE uses `content_block_delta`,
OpenAI's uses `choices[].delta.content` and a `data: [DONE]` sentinel — but each
provider hides that behind the interface, emitting the same `StreamChunk`.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  caller (chat loop / config / tools)                          │
│        │  constructLLM("openai", opts)                        │
│        ▼                                                      │
│  ┌───────────────┐   name → constructor                      │
│  │ providerRegistry │  "anthropic" → NewAnthropicProvider     │
│  └───────────────┘   "openai"    → NewOpenAIProvider          │
│        │ returns LLM (interface)                              │
│        ▼                                                      │
│   ┌─────────┐  StreamChat(ctx, sys, msgs, tools)             │
│   │   LLM   │───────────────┬───────────────┐               │
│   └─────────┘               ▼               ▼               │
│              AnthropicProvider        OpenAIProvider          │
│              decode content_block     decode delta.content    │
│                     │                       │                │
│                     └────────► StreamChunk ◄┘  (same type)   │
└──────────────────────────────────────────────────────────────┘
```

The most load-bearing 30-some lines are the interface plus the shared collector —
the part that makes "implement one method, get the rest free" true (excerpt from
[`agents/s02-provider-abstraction/provider.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s02-provider-abstraction/provider.go)):

```go
type LLM interface {
	StreamChat(ctx context.Context, system string, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
	Complete(ctx context.Context, system string, messages []Message) (string, error)
	Name() string
}

// Complete drains a provider's StreamChat into a single assembled string. This
// is the one place the "collect the stream" logic lives — every provider's
// Complete method delegates here, exactly as upstream's BaseLLM._complete loops
// over _streamComplete once for all subclasses (core/llm/index.ts L1456-1466).
func Complete(ctx context.Context, p LLM, system string, messages []Message) (string, error) {
	stream, err := p.StreamChat(ctx, system, messages, nil)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			sb.WriteString(chunk.Text)
		case "error":
			return sb.String(), chunk.Err
		}
	}
	if err := ctx.Err(); err != nil {
		return sb.String(), err
	}
	return sb.String(), nil
}
```

And the registry that makes provider choice data-driven (excerpt from
[`registry.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s02-provider-abstraction/registry.go)):

```go
var providerRegistry = map[string]constructor{
	"anthropic": func(o LLMOptions) LLM { return NewAnthropicProvider(o.APIKey, o.Model, o.BaseURL) },
	"openai":    func(o LLMOptions) LLM { return NewOpenAIProvider(o.APIKey, o.BaseURL, o.Model) },
}

func constructLLM(name string, opts LLMOptions) (LLM, error) {
	build, ok := providerRegistry[name]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q (registered: %v)", name, registeredProviders())
	}
	return build(opts), nil
}
```

**Four non-obvious points**:

1. **`Complete` is a free function, not an interface method body.** Go
   interfaces can't carry default implementations, so the shared "drain the
   stream" logic lives in a top-level `Complete(ctx, p, ...)` that each
   provider's one-line `Complete` method calls. Same outcome as upstream's
   base-class method — written once — without inheritance.
2. **The registry stores constructors, not instances.** The map values are
   `func(LLMOptions) LLM`, so every `constructLLM` call yields a fresh,
   independently-configured provider. The registry holds recipes, not shared
   mutable objects.
3. **Unknown name → error, never panic.** `constructLLM` returns
   `(LLM, error)`. A typo in a provider name (very likely once s03 reads it from
   a config file) surfaces as a debuggable message listing the known providers,
   not a crash.
4. **Tools ride the same `StreamChat` seam.** Adding `tools []ToolSchema` to the
   signature (and a `ToolUse *ContentBlock` to `StreamChunk`) means a streamed
   reply can now carry a `tool_use` block. s02 only surfaces it on the channel;
   s06 executes it — but the interface is ready, so no signature churn later.

## What Changed

```diff
 type StreamChunk struct {
-	Type string `json:"type"` // "text" | "done" | "error"
-	Text string `json:"text,omitempty"`
-	Err  error  `json:"-"`
+	Type    string        `json:"type"` // "text" | "tool_use" | "done" | "error"
+	Text    string        `json:"text,omitempty"`
+	ToolUse *ContentBlock `json:"tool_use,omitempty"`
+	Err     error         `json:"-"`
 }

 type LLM interface {
-	StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error)
+	StreamChat(ctx context.Context, system string, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
+	Complete(ctx context.Context, system string, messages []Message) (string, error)
+	Name() string
 }

-// main(): hand-wired switch
-switch *provider {
-case "anthropic": p = NewAnthropicProvider(...)
-default:          p = NewOpenAIProvider(...)
-}
+// main(): data-driven registry
+p, err := constructLLM(prof.Registry, LLMOptions{APIKey: apiKey, Model: model, BaseURL: url})
```

Semantically: s01 had *an* interface but only one method and a hard-coded call
site. s02 turns the interface into a real abstraction layer — `Complete` and
`Name` make it useful beyond a single loop, and the `switch` is replaced by a
lookup table. The two providers are now interchangeable *data*, not branches in
control flow. That is the shift from "we happen to support two backends" to "the
system is open to N backends".

## Try It

```bash
cd agents/s02-provider-abstraction

# offline — no API key, replays recorded SSE through both providers
GOWORK=off go test -count=1 -v ./...

# live: the registry builds the backend named by -provider
ANTHROPIC_API_KEY=sk-... go run . -provider anthropic "explain a Go channel in one sentence"
OPENAI_API_KEY=sk-...    go run . -provider openai    "same question"

# every non-anthropic name reuses the ONE OpenAI-compatible constructor
DEEPSEEK_API_KEY=sk-...  go run . -provider deepseek  "same question"
GROQ_API_KEY=sk-...      go run . -provider groq      "same question"
```

Expected output shape:

```
$ go test ./...
ok  	learn-continue/s02	1.4s

$ go run . -provider openai "say hi in three words"
Hello there, friend          # text streams token-by-token; exact words vary

# unknown provider is a clean error, not a panic:
$ go run . -provider gemini "hi"
unknown -provider "gemini"
```

## Upstream Source Reading

The equivalent lives in `core/llm/index.ts`. Upstream's `BaseLLM` is an abstract
class, not a Go interface, but the polymorphism is identical: a public
`streamChat` delegates to a provider-specific `_streamChat`, and base-class
methods written once (`_complete`) are inherited by every provider. The excerpt
below is that load-bearing pair — the direct model for our `Complete` collector.

```upstream:core/llm/index.ts#L1436-L1466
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
    let completion = "";
    for await (const chunk of this._streamComplete(prompt, signal, options)) {
      completion += chunk;
    }
    return completion;
  }
```

**Reading notes**:

- **`_complete` is our `Complete`**: upstream collects the stream into a string
  with `completion += chunk`; we do the same with a `strings.Builder` (O(n) vs
  O(n²)) in a top-level function instead of a base-class method, because Go
  interfaces have no default bodies.
- **`_streamChat` default vs override**: this base version is a *fallback* for
  providers that only know `_streamComplete`. Anthropic (Anthropic.ts L403) and
  OpenAI (OpenAI.ts L515) OVERRIDE it with real chat decoding — that override is
  precisely what our two `StreamChat` methods do.
- **`AbortSignal` vs `ctx`**: upstream threads a `signal` for cancellation; we
  thread a `context.Context` and honour it in the channel `select`.
- **`static providerName`**: the field at index.ts L92 is the key upstream's
  `LLMClasses` registry constructs by — our `Name()` + `providerRegistry` map.
  Upstream's `llmFromDescription` is the construct-by-name we shrank into
  `constructLLM`.
- **What we keep correct-but-imperfect**: upstream's `streamChat` (L1118) also
  compiles messages to fit the context window and logs telemetry. We drop both;
  the abstraction is faithful, the bookkeeping is out of scope.

**Read further**: start at `core/llm/index.ts` → `BaseLLM` (L91), follow
`static providerName` into `core/llm/llms/index.ts`'s `LLMClasses` array and
`llmFromDescription`, then read `core/config/load.ts`'s role resolution. That
trace is the real-source map for s02 → s03.

---

**Next**: s03 stops choosing the provider from a CLI flag and reads it from
`config.yaml`, resolving a different model per role (chat vs embed vs edit). The
registry from this chapter stays; only who calls it changes.
