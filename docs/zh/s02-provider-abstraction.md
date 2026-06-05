---
title: "s02 · 提供方抽象"
chapter: 2
slug: s02-provider-abstraction
est_read_min: 12
---

# s02 · 提供方抽象

> 教什么：让 Continue 用同一个聊天循环对接 80+ 种模型的机制 —— **提供方多态**。我们
> 定义一个 `LLM` 接口，给它两个具体实现（Anthropic 原生 + 任意 OpenAI 兼容端点），
> 再加一个 `constructLLM(name, opts)` 注册表，于是 provider 由一个**字符串**选定。它
> 单独成章，是因为之后每一个功能 —— 配置、工具、自动补全、编辑 —— 都面向这一个接口
> 编写，而非面向任何具体后端。

---

## Problem / 问题

s01 证明了一条用户消息能变成流式回复。但它在一处取了巧：CLI 用 `switch *provider`
亲手挑后端，聊天循环恰好调用了这个 switch 构造出的那个具体 provider。两个 provider
时这能用，八十个时就崩。

s02 真正要回答的是：**怎样在不改聊天循环、不改工具执行器、不改自动补全引擎、不改任何
下游的前提下，把 Anthropic 换成 OpenAI —— 或 DeepSeek、或本地 vLLM？** 上游的答案是
一个 1500 行的抽象类 `BaseLLM`（每个 provider 都继承它），外加一个注册表
（`LLMClasses` + `llmFromDescription`），按名字从配置里实例化其中之一。这对一个想法
来说面太大了。本章把想法本身剥出来：一个接口、其后两个实现、一张"名字 → 构造器"的
映射表。

## Solution / 解决方案

面向接口编程，按名字构造。三个决策撑起本章：

1. **一个所有后端都满足的 `LLM` 接口。** `StreamChat`（s01 的流式原语，现在多了
   `tools` 参数）、`Complete`（非流式的便捷方法）、`Name`（provider 标识）。上游的
   `BaseLLM` 是同一份契约，只是用抽象类表达；Go 更偏好小接口。
2. **共享行为只写一次，不每个 provider 各写一遍。** `Complete` 是一个**自由函数**：
   排空 `StreamChat` 并拼接 —— 每个 provider 的 `Complete` 方法都委托给它。这对应上游
   的 `BaseLLM._complete`：为所有子类统一遍历一次 `_streamComplete`。provider 永远只
   实现流式方法，派生出来的一切免费获得。
3. **注册表把"名字 → 构造器"映射起来。** `constructLLM("openai", opts)` 返回一个
   `LLM`。新增 provider 是注册一条目，而不是在每个调用点改 `switch`（开闭原则）。未知
   名字是带类型的 error，而非 panic —— 配置里打错一个字不能让助手崩掉。

线格式仍然不同 —— Anthropic 的 SSE 用 `content_block_delta`，OpenAI 用
`choices[].delta.content` 加 `data: [DONE]` 哨兵 —— 但每个 provider 都把这些藏在接口
之后，对外吐出同样的 `StreamChunk`。

## How It Works / 工作原理

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  调用方（聊天循环 / 配置 / 工具）                              │
│        │  constructLLM("openai", opts)                        │
│        ▼                                                      │
│  ┌───────────────┐   名字 → 构造器                            │
│  │ providerRegistry │  "anthropic" → NewAnthropicProvider     │
│  └───────────────┘   "openai"    → NewOpenAIProvider          │
│        │ 返回 LLM（接口）                                     │
│        ▼                                                      │
│   ┌─────────┐  StreamChat(ctx, sys, msgs, tools)             │
│   │   LLM   │───────────────┬───────────────┐               │
│   └─────────┘               ▼               ▼               │
│              AnthropicProvider        OpenAIProvider          │
│              解码 content_block       解码 delta.content      │
│                     │                       │                │
│                     └────────► StreamChunk ◄┘  （同一类型）  │
└──────────────────────────────────────────────────────────────┘
```

最 load-bearing 的 30 来行是接口加上共享收集器 —— 正是让"实现一个方法、其余免费获得"
成立的那部分（节选自
[`agents/s02-provider-abstraction/provider.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s02-provider-abstraction/provider.go)）：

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

以及让 provider 选择数据化的注册表（节选自
[`registry.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s02-provider-abstraction/registry.go)）：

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

**四个非显然之处**：

1. **`Complete` 是自由函数，不是接口方法体。** Go 接口不能带默认实现，所以共享的"排空
   流"逻辑放在顶层函数 `Complete(ctx, p, ...)` 里，由每个 provider 一行的 `Complete`
   方法调用。结果与上游基类方法相同 —— 只写一次 —— 但不依赖继承。
2. **注册表存的是构造器，不是实例。** map 的值是 `func(LLMOptions) LLM`，所以每次
   `constructLLM` 都产出一个全新、独立配置的 provider。注册表存的是配方，不是共享的可
   变对象。
3. **未知名字 → error，绝不 panic。** `constructLLM` 返回 `(LLM, error)`。provider 名
   打错（s03 从配置文件读它后极易发生）会以可调试的消息浮现，列出已知 provider，而非
   崩溃。
4. **工具走同一条 `StreamChat` 缝。** 给签名加上 `tools []ToolSchema`（并给
   `StreamChunk` 加 `ToolUse *ContentBlock`），意味着流式回复现在能携带 `tool_use`
   block。s02 只把它吐到通道上；s06 执行它 —— 但接口已就绪，之后无需改签名。

## What Changed / 与 s01 的变化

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

-// main(): 亲手布线的 switch
-switch *provider {
-case "anthropic": p = NewAnthropicProvider(...)
-default:          p = NewOpenAIProvider(...)
-}
+// main(): 数据驱动的注册表
+p, err := constructLLM(prof.Registry, LLMOptions{APIKey: apiKey, Model: model, BaseURL: url})
```

语义上：s01 有"一个"接口，但只有一个方法和一个写死的调用点。s02 把接口变成真正的抽象
层 —— `Complete` 和 `Name` 让它在单个循环之外也有用，`switch` 被查找表取代。两个
provider 现在是可互换的**数据**，而非控制流里的分支。这就是从"我们碰巧支持两个后端"到
"系统对 N 个后端开放"的转变。

## Try It / 动手试一试

```bash
cd agents/s02-provider-abstraction

# 离线 —— 无需 API key，把录制的 SSE 喂给两个 provider 回放
GOWORK=off go test -count=1 -v ./...

# 在线：注册表构造 -provider 指定的后端
ANTHROPIC_API_KEY=sk-... go run . -provider anthropic "explain a Go channel in one sentence"
OPENAI_API_KEY=sk-...    go run . -provider openai    "same question"

# 每个非 anthropic 的名字都复用那一个 OpenAI 兼容构造器
DEEPSEEK_API_KEY=sk-...  go run . -provider deepseek  "same question"
GROQ_API_KEY=sk-...      go run . -provider groq      "same question"
```

期望输出形态：

```
$ go test ./...
ok  	learn-continue/s02	1.4s

$ go run . -provider openai "say hi in three words"
Hello there, friend          # 文本逐 token 流出；具体词随模型而变

# 未知 provider 是干净的报错，不是 panic：
$ go run . -provider gemini "hi"
unknown -provider "gemini"
```

## Upstream Source Reading / 上游源码阅读

等价物在 `core/llm/index.ts`。上游的 `BaseLLM` 是抽象类，不是 Go 接口，但多态是一致
的：公开的 `streamChat` 委托给 provider 专属的 `_streamChat`，而只写一次的基类方法
（`_complete`）被每个 provider 继承。下面节选的就是那对 load-bearing 的方法 —— 我们
`Complete` 收集器的直接原型。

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

**对照阅读要点**：

- **`_complete` 就是我们的 `Complete`**：上游用 `completion += chunk` 把流收集成字符
  串；我们用 `strings.Builder`（O(n) 而非 O(n²)），放在顶层函数而非基类方法里，因为
  Go 接口没有默认方法体。
- **`_streamChat` 默认 vs 重写**：这个基类版本是给只会 `_streamComplete` 的 provider
  的**兜底**。Anthropic（Anthropic.ts L403）和 OpenAI（OpenAI.ts L515）用真正的 chat
  解码**重写**了它 —— 这个重写正是我们两个 `StreamChat` 方法在做的事。
- **`AbortSignal` vs `ctx`**：上游用 `signal` 串起取消；我们串 `context.Context`，并在
  通道的 `select` 里遵守它。
- **`static providerName`**：index.ts L92 的这个字段是上游 `LLMClasses` 注册表构造时
  的键 —— 对应我们的 `Name()` + `providerRegistry` 映射。上游的 `llmFromDescription`
  就是我们浓缩成 `constructLLM` 的那个按名字构造。
- **我们故意保留的"正确但不完美"**：上游的 `streamChat`（L1118）还会把消息编译到适配
  上下文窗口，并记录遥测。我们都略去；抽象忠实，记账则不在范围内。

**想读更多**：从 `core/llm/index.ts` 的 `BaseLLM`（L91）入手，跟着 `static
providerName` 进 `core/llm/llms/index.ts` 的 `LLMClasses` 数组和
`llmFromDescription`，再读 `core/config/load.ts` 的按角色解析。这条线就是 s02 → s03
的真实代码地图。

---

**下一节预告**：s03 不再用 CLI flag 选 provider，而是从 `config.yaml` 读取，并按角色
（chat vs embed vs edit）解析出不同模型。本章的注册表保留不变；改变的只是谁来调用它。
