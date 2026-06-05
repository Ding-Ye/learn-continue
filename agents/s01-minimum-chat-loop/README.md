# s01 · Minimum chat loop / 最小聊天循环

> The smallest runnable slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> `core/llm` layer: a streaming LLM Provider + a tiny loop that sends one
> message and prints the reply as it streams in.
>
> continue 的 `core/llm` 层最小可运行切片：一个流式 LLM Provider，加上一个发送单条
> 消息、边流边打印回复的微型循环。

---

## What this teaches / 教什么

**EN** — How a single user message becomes a *streamed* assistant reply. We build
an Anthropic-shaped `Message` / `ContentBlock` model, a `Provider` interface whose
`StreamChat` returns a **channel of `StreamChunk`** (the Go analogue of upstream's
`AsyncGenerator`), two concrete providers that decode an SSE stream
(`AnthropicProvider`, `OpenAIProvider`), and a `Chat()` loop that ranges over the
channel, prints each delta, and assembles the full text. This is the Go mirror of
`BaseLLM.streamChat`'s `for await (const chunk of _streamChat(...)) yield ...`.

**ZH** — 一条用户消息如何变成**流式**的助手回复。我们实现 Anthropic 风格的
`Message` / `ContentBlock`，一个 `Provider` 接口（其 `StreamChat` 返回
**`StreamChunk` 通道** —— 上游 `AsyncGenerator` 的 Go 对应物），两个解码 SSE 流的
具体 provider（`AnthropicProvider`、`OpenAIProvider`），以及一个 `Chat()` 循环：
遍历通道、打印每个增量、拼装完整文本。这正是 `BaseLLM.streamChat` 中
`for await (const chunk of _streamChat(...)) yield ...` 的 Go 翻版。

> s02 generalizes the provider abstraction; s06 adds tool calling on these blocks.
> s02 进一步泛化 provider 抽象；s06 在这些 block 上加入工具调用。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | `Message` / `ContentBlock` / `StreamChunk` types, the `LLM`/`Provider` interface, `AnthropicProvider` + SSE decode |
| `provider_openai.go` | `OpenAIProvider` — streams from any OpenAI-compatible endpoint, translates at the wire boundary |
| `chat.go` | `Chat(ctx, provider, system, prompt, w)` — the minimal streaming loop |
| `main.go` | CLI: provider profiles + `-provider` / `-model` / `-base-url` flags |
| `chat_test.go` | fakeProvider-driven loop tests (assemble, return, system prompt, error) |
| `provider_openai_test.go` | Anthropic SSE decode, OpenAI delta decode, bad-status error, HTTP round-trip, cancellation |

## Run it / 运行

```bash
cd agents/s01-minimum-chat-loop

# Anthropic (default). Set the key for whichever provider you pick.
export ANTHROPIC_API_KEY=sk-ant-...
go run . "explain a goroutine in one sentence"

# Any OpenAI-compatible backend via -provider:
export DEEPSEEK_API_KEY=sk-...
go run . -provider deepseek "say hello"

# Self-hosted (vLLM / SGLang / Ollama OpenAI-compat):
go run . -provider local -model llama-3.3 -base-url http://localhost:8000/v1 "hi"
```

Provider profiles: `anthropic | openai | deepseek | moonshot | qwen | groq | openrouter | local`
(each reads its own `*_API_KEY` env var — run with no args to see the table).

You should see the reply **stream in progressively**, then a trailing newline.
See `testdata/expected.txt` for the output shape.

回复会**逐步流式输出**，最后跟一个换行。输出形态见 `testdata/expected.txt`。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are fully offline — `fakeProvider` and `httptest` stand in for the network,
so **no API key is needed** to run them.

测试完全离线 —— `fakeProvider` 与 `httptest` 替代网络，跑测试**无需 API key**。

## Key idea / 核心心智模型

TypeScript streams everything with `AsyncGenerator<T>` + an `AbortSignal`. Go has
no async generators, so we model a stream as `(<-chan StreamChunk, error)` plus a
`context.Context`. The producer goroutine closes the channel when done and stops
on `ctx.Done()`; the consumer just `range`s. This one pairing recurs in every
later session.

TypeScript 用 `AsyncGenerator<T>` + `AbortSignal` 表达一切流。Go 没有 async
generator，于是我们用 `(<-chan StreamChunk, error)` + `context.Context` 建模流：
生产者 goroutine 结束时关闭通道、在 `ctx.Done()` 时停止；消费者只需 `range`。
这一组合会在之后每一节反复出现。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s01-minimum-chat-loop.md`](../../docs/en/s01-minimum-chat-loop.md) · [`docs/zh/s01-minimum-chat-loop.md`](../../docs/zh/s01-minimum-chat-loop.md)
- Upstream excerpt: [`upstream-readings/s01-minimum-chat-loop.ts`](../../upstream-readings/s01-minimum-chat-loop.ts)
- Real source: `core/llm/index.ts` `BaseLLM.streamChat` (L1118); `core/llm/streamChat.ts` `llmStreamChat` (L11)
