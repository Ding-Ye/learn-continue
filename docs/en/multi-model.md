---
title: "Multi-model guide"
chapter: M
slug: multi-model
est_read_min: 8
---

# Multi-model guide (DeepSeek / Qwen / self-hosted …)

> What this teaches: every chapter that calls an LLM goes through one provider
> interface, so the mini-Continue runs against Anthropic, any OpenAI-compatible
> endpoint, or a local model with a single flag.

## Why multi-model / 为什么要多模型

Upstream Continue ships 80+ provider classes (`core/llm/llms/`). Our mini keeps the
same idea with a far smaller surface: one streaming provider interface and two
concrete implementations — native Anthropic and an OpenAI-compatible client. Because
the chat loop (s01) and the provider registry (s02) depend only on that interface,
you can point the whole curriculum at **DeepSeek, Qwen, Moonshot/Kimi, Groq,
OpenRouter, or a local vLLM/SGLang server** without changing chapter logic.

## The Provider abstraction / Provider 抽象

- `agents/s01-minimum-chat-loop/provider.go` defines the streaming interface and the
  Anthropic SSE decoder; `provider_openai.go` implements the OpenAI-compatible
  `/chat/completions` stream.
- `agents/s02-provider-abstraction/registry.go` generalises construction: `constructLLM(name, opts)`
  returns the right provider, mirroring Continue's `core/llm/llms/index.ts` registry.

The loop never imports a concrete provider — swapping a backend is a constructor
choice, not a rewrite.

## One-line swap / 一行切换

```bash
# Anthropic (default)
export ANTHROPIC_API_KEY=sk-ant-...
go run . "explain this function"

# DeepSeek
export DEEPSEEK_API_KEY=sk-...
go run . -provider deepseek -model deepseek-chat "explain this function"

# Local (OpenAI-compatible)
go run . -provider local -base-url http://localhost:8000/v1 -model my-model "..."
```

| Profile | Env var | Default base URL |
|---|---|---|
| anthropic | `ANTHROPIC_API_KEY` | api.anthropic.com (native) |
| openai | `OPENAI_API_KEY` | api.openai.com/v1 |
| deepseek | `DEEPSEEK_API_KEY` | api.deepseek.com/v1 |
| moonshot | `MOONSHOT_API_KEY` | api.moonshot.cn/v1 |
| qwen | `DASHSCOPE_API_KEY` | dashscope.aliyuncs.com/compatible-mode/v1 |
| groq | `GROQ_API_KEY` | api.groq.com/openai/v1 |
| openrouter | `OPENROUTER_API_KEY` | openrouter.ai/api/v1 |
| local | `OPENAI_API_KEY` | http://localhost:8000/v1 |

## Mapping to upstream Continue / 与上游 Continue 的对应

Continue's `BaseLLM` (`core/llm/index.ts`) defines `streamChat` / `streamComplete` /
`streamFim` / `embed`; each provider under `core/llm/llms/` (Anthropic.ts, OpenAI.ts,
Ollama.ts, …) implements the wire details, and `core/llm/llms/index.ts` constructs
one by name from config. Our s02 registry mirrors that factory with the
Anthropic-native + OpenAI-compatible families.

## Caveats / 注意事项

- **Streaming differences**: providers frame SSE slightly differently; our OpenAI
  client targets the common delta shape.
- **Capabilities vary**: tool-calling, FIM (s08), and embeddings (s05) are not
  uniformly supported across backends — pick a model that has what a chapter needs.
- **Context windows** differ; tune accordingly.
- **Some chapters don't call an LLM** (s03 config, s09 streaming diff are pure
  mechanism demos); multi-model only affects chapters that talk to a provider.
