---
title: "多模型接入指南"
chapter: M
slug: multi-model
est_read_min: 8
---

# 多模型接入指南（DeepSeek / Qwen / 自托管 …）

> 教什么：每个调用 LLM 的章节都走同一个 provider 接口，所以只改一个参数，mini-Continue
> 就能跑在 Anthropic、任意 OpenAI 兼容端点，或本地模型上。

## Why multi-model / 为什么要多模型

上游 Continue 自带 80+ provider 类（`core/llm/llms/`）。我们的 mini 保留同样的思想，接口面
小得多：一个流式 provider 接口，两个具体实现——Anthropic 原生与 OpenAI 兼容客户端。因为
chat loop（s01）和 provider 注册表（s02）都只依赖这个接口，你可以把整套课程指向
**DeepSeek、Qwen、Moonshot/Kimi、Groq、OpenRouter，或本地 vLLM/SGLang**，而不改章节逻辑。

## The Provider abstraction / Provider 抽象

- `agents/s01-minimum-chat-loop/provider.go` 定义流式接口与 Anthropic SSE 解码器；
  `provider_openai.go` 实现 OpenAI 兼容的 `/chat/completions` 流。
- `agents/s02-provider-abstraction/registry.go` 把构造一般化：`constructLLM(name, opts)`
  返回对应 provider，对应上游 `core/llm/llms/index.ts` 的注册表。

loop 从不 import 具体 provider——换后端只是构造选择，不是重写。

## One-line swap / 一行切换

```bash
# Anthropic（默认）
export ANTHROPIC_API_KEY=sk-ant-...
go run . "explain this function"

# DeepSeek
export DEEPSEEK_API_KEY=sk-...
go run . -provider deepseek -model deepseek-chat "explain this function"

# 本地（OpenAI 兼容）
go run . -provider local -base-url http://localhost:8000/v1 -model my-model "..."
```

| Profile | 环境变量 | 默认 base URL |
|---|---|---|
| anthropic | `ANTHROPIC_API_KEY` | api.anthropic.com（原生） |
| openai | `OPENAI_API_KEY` | api.openai.com/v1 |
| deepseek | `DEEPSEEK_API_KEY` | api.deepseek.com/v1 |
| moonshot | `MOONSHOT_API_KEY` | api.moonshot.cn/v1 |
| qwen | `DASHSCOPE_API_KEY` | dashscope.aliyuncs.com/compatible-mode/v1 |
| groq | `GROQ_API_KEY` | api.groq.com/openai/v1 |
| openrouter | `OPENROUTER_API_KEY` | openrouter.ai/api/v1 |
| local | `OPENAI_API_KEY` | http://localhost:8000/v1 |

## Mapping to upstream Continue / 与上游 Continue 的对应

Continue 的 `BaseLLM`（`core/llm/index.ts`）定义 `streamChat` / `streamComplete` /
`streamFim` / `embed`；`core/llm/llms/` 下每个 provider（Anthropic.ts、OpenAI.ts、
Ollama.ts……）实现具体 wire 细节，`core/llm/llms/index.ts` 按名字从配置构造其一。我们的
s02 注册表用 Anthropic 原生 + OpenAI 兼容两大家族复刻了这个工厂。

## Caveats / 注意事项

- **流式差异**：各家 SSE 分帧略有不同；我们的 OpenAI 客户端面向通用 delta 形态。
- **能力差异**：tool-calling、FIM（s08）、embedding（s05）在各后端支持不一——按章节需要选模型。
- **上下文窗口**不同，需相应调整。
- **有些章节不调用 LLM**（s03 config、s09 streaming diff 是纯机制 demo）；多模型只影响
  真正对接 provider 的章节。
