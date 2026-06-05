# s02 · Provider abstraction / 提供方抽象

> Generalize s01's single streaming call into a swappable *family* of LLM
> providers, all behind one interface, constructed by name through a registry —
> the Go mirror of [continuedev/continue](https://github.com/continuedev/continue)'s
> `BaseLLM` polymorphism.
>
> 把 s01 的单个流式调用泛化成一族可互换的 LLM provider：统一接口、通过注册表按名字
> 构造 —— continue 的 `BaseLLM` 多态的 Go 翻版。

---

## What this teaches / 教什么

**EN** — How to swap Anthropic for OpenAI (or DeepSeek, Groq, a local vLLM…)
*without touching the chat loop*. We redeclare the canonical types (`Message`,
`ContentBlock`, `StreamChunk`, now with a `ToolUse` field and a `ToolSchema`),
define one `LLM` interface (`StreamChat` + `Complete` + `Name`) that every
backend satisfies, give it two concrete implementations (`AnthropicProvider`,
`OpenAIProvider`) that decode their own SSE wire formats, and add a
**`constructLLM(name, opts)` registry** that builds a provider from a string.
`Complete` is defined ONCE as a free function that drains the stream — exactly
how upstream's `BaseLLM._complete` loops over `_streamComplete` for all
subclasses.

**ZH** — 如何在**不动聊天循环**的前提下，把 Anthropic 换成 OpenAI（或 DeepSeek、
Groq、本地 vLLM……）。我们重新声明规范类型（`Message`、`ContentBlock`、
`StreamChunk`，新增 `ToolUse` 字段与 `ToolSchema`），定义一个所有后端都满足的
`LLM` 接口（`StreamChat` + `Complete` + `Name`），给它两个具体实现
（`AnthropicProvider`、`OpenAIProvider`，各自解码自己的 SSE 线格式），并加上
**`constructLLM(name, opts)` 注册表** —— 用一个字符串构造 provider。`Complete`
只定义一次（一个排空流的自由函数），正如上游 `BaseLLM._complete` 为所有子类统一
遍历 `_streamComplete`。

> Builds on s01 (the streaming primitive); feeds s03, where the registry is
> driven by `config.yaml` instead of a CLI flag.
> 建立在 s01（流式原语）之上；为 s03 铺路 —— 那里注册表由 `config.yaml` 驱动，而非
> CLI flag。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types (`Message` / `ContentBlock` / `ToolSchema` / `StreamChunk`), the `LLM` interface, the shared `Complete` collector, `AnthropicProvider` + SSE decode (incl. tool_use assembly) |
| `provider_openai.go` | `OpenAIProvider` — same interface, translates Anthropic-style ⇄ OpenAI Chat Completions at the wire boundary |
| `registry.go` | `constructLLM(name, opts)` + `providerRegistry` map — construct-by-name, unknown name → error |
| `main.go` | CLI: provider profiles, `-provider` flag, builds via `constructLLM` (no more `switch`) |
| `provider_test.go` | 6 offline tests (anthropic encode, openai translate, registry by name, unknown error, stream assembled ×2 providers, tool_use assembly) |
| `testdata/expected.txt` | canonical expected stream-assembly shapes |

## Run it / 运行

```bash
cd agents/s02-provider-abstraction

# offline — no API key needed
GOWORK=off go test -count=1 ./...

# live: pick a backend by name; the registry builds it
ANTHROPIC_API_KEY=sk-... go run . -provider anthropic "explain a Go channel in one sentence"
OPENAI_API_KEY=sk-...    go run . -provider openai    "same question"
DEEPSEEK_API_KEY=sk-...  go run . -provider deepseek  "same question"   # reuses the OpenAI constructor
```

`-provider` accepts: `anthropic`, `openai`, `deepseek`, `moonshot`, `qwen`,
`groq`, `openrouter`, `local`. Everything except `anthropic` routes through the
one OpenAI-compatible constructor — that reuse is the whole point of the
abstraction.

## The one idea / 一句话

**EN** — Depend on the interface, construct by name. The chat loop, the registry,
and every future feature speak only to `LLM`; adding a provider is "register one
entry", never "edit a switch".

**ZH** — 面向接口编程，按名字构造。聊天循环、注册表、以及未来每个功能都只跟 `LLM`
打交道；新增一个 provider 是"注册一条目"，而不是"改一处 switch"。

## Upstream / 上游

- `core/llm/index.ts` — `BaseLLM` (L91), `streamChat` (L1118), `_streamChat` /
  `_complete` defaults (L1436–L1466)
- `core/llm/llms/Anthropic.ts` — `Anthropic` class (L35), `handleResponse`
  (L265), `_streamChat` (L403)
- `core/llm/llms/OpenAI.ts` — `OpenAI` class (L201), `_streamChat` (L515)

See `docs/{zh,en}/s02-provider-abstraction.md` for the full six-section walk-through
and `upstream-readings/s02-provider-abstraction.ts` for the annotated source.
