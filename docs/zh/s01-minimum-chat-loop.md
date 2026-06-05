---
title: "s01 · 最小聊天循环"
chapter: 1
slug: s01-minimum-chat-loop
est_read_min: 9
---

# s01 · 最小聊天循环

> 教什么：Continue 每个功能底下都有的同一个机制 —— 一次流式聊天调用。我们实现一个
> Anthropic 风格的 Provider，其 `StreamChat` 产出文本块，再配上打印这些块的最小循环。
> 它单独成章，是因为「流式」正是整套课程赖以站立的原语。

---

## Problem

Continue 的聊天面板是「活」的：你提问，答案一个词一个词地敲出来，而不是先冻结十秒、
再砸下一整面墙的文字。这种「活」不是装饰 —— 它是 `core/llm` 层的核心契约，其它所有
功能（工具调用、行内编辑、自动补全）都建立在同一套「流式块」管道之上。

所以在做那一切之前，必须先干净地回答一个问题：**一条用户消息如何变成一串助手文本？**
上游用一个 1500 行的 `BaseLLM` 类和一个 async generator（`streamChat`）来回答 —— 它在
解码 provider 的 SSE 流时逐块 `yield` 增量。一个想法摊开了这么大的表面积。本章把这个
想法单独剥出来：一条消息进，一个文本块通道出，边到边打印 —— 别无他物。

## Solution

把流建模成一个 Go 通道。上游的 `streamChat` 是用 `for await` 消费的
`AsyncGenerator<ChatMessage>`；Go 没有 async generator，于是 `Provider.StreamChat`
返回 `(<-chan StreamChunk, error)`，循环用 `for ... range` 消费它。一个
`context.Context` 扮演上游 `AbortSignal` 的角色，负责取消。

三个决策撑起本章：

1. **流是带类型的块通道**，不是回调，也不是一个大字符串。
   `StreamChunk{Type: "text"|"done"|"error"}` 让消费者能对每个事件作出反应；
   关闭通道即表示「流结束」。
2. **每个 provider 在同一个接口背后解码自己的线格式。** Anthropic 的 SSE
   （`content_block_delta`）与 OpenAI 的 SSE（`choices[].delta.content`，以
   `data: [DONE]` 收尾）在线上长得不同，但都产出同样的 `StreamChunk`。循环永远不知道
   自己在跟哪个后端说话 —— 这正是 s02 所依赖的多态。
3. **HTTP 往返是同步的，而响应体是流式的。** 非 2xx 状态会在任何块之前作为 `error`
   返回，让调用方快速失败；只有 2xx 的响应体才交给一个 goroutine，由它把增量泵进通道。

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  用户 prompt                                                   │
│      │                                                         │
│      ▼                                                         │
│  Chat() ──StreamChat(ctx,system,msgs)──▶ Provider             │
│      │                                      │ POST + 流式      │
│      │                                      ▼                  │
│      │                                  SSE 字节               │
│      │                                      │ 解码             │
│      ◀───── <-chan StreamChunk ─────────────┘                 │
│      │   {text}{text}{text}…{done}                            │
│      ▼                                                         │
│  打印增量  +  strings.Builder.WriteString  ──▶ 完整回复       │
└──────────────────────────────────────────────────────────────┘
```

核心循环（节选自 [`agents/s01-minimum-chat-loop/chat.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/llm/index.ts)）：

```go
func Chat(ctx context.Context, p Provider, system, userPrompt string, w io.Writer) (string, error) {
	messages := []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: userPrompt}}},
	}

	stream, err := p.StreamChat(ctx, system, messages)
	if err != nil {
		return "", fmt.Errorf("start stream: %w", err)
	}

	// 用 strings.Builder 拼装，而非 `+=`：循环里的字符串拼接是 O(n²)，
	// builder 是 O(n)。上游也是 push 进数组、最后只 join 一次。
	var assembled strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			assembled.WriteString(chunk.Text)
			fmt.Fprint(w, chunk.Text) // 增量一到就回显
		case "error":
			return assembled.String(), chunk.Err
		case "done":
			// 终止标记；通道随后即关闭
		}
	}

	if err := ctx.Err(); err != nil {
		return assembled.String(), err // 流中途被取消
	}
	return assembled.String(), nil
}
```

**四个非显然之处**：

1. **`range` 通道就是整个循环。** 当生产者 goroutine 关闭通道，`range` 自然退出 ——
   不需要单独维护一个「结束了吗？」的标志位。`"done"` 块只是礼节性标记，真正终结循环的
   是「关闭」。
2. **错误以「带内」方式作为一个块传递。** 流中途的读取失败变成
   `StreamChunk{Type:"error"}`，而不是第二个返回值，于是消费者在一个 `switch` 里同时
   处理成功与失败，并保留已拿到的部分文本。
3. **用 `strings.Builder`，不用 `s += chunk`。** 这呼应上游显式写下的 O(n²)→O(n)
   注释：先累积进缓冲、最后一次性物化。
4. **取消在循环之后检查。** 若 `ctx` 被取消，生产者停止并关闭通道；随后 `ctx.Err()`
   让 `Chat` 把「被中止的回复」与「完整回复」区分开。

## What Changed

s01 是第一章 —— 没有上一节可供 diff。它是之后每一章都要在其上变形的基线。它确立的核心
类型：

```go
// 一个对话轮次 + 其标签联合内容块（Anthropic 线格式）。
type Message struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
}
type ContentBlock struct {
	Type string `json:"type"` // "text"（s06 点亮 tool_use / tool_result）
	Text string `json:"text,omitempty"`
	// ... id / name / input / tool_use_id / content 留给后续章节
}

// 一个流式增量 —— 通道上的单位。
type StreamChunk struct {
	Type string `json:"type"` // "text" | "done" | "error"
	Text string `json:"text,omitempty"`
	Err  error  `json:"-"`
}

// 可插拔后端契约（AsyncGenerator + AbortSignal 的 Go 对应物）。
type LLM interface {
	StreamChat(ctx context.Context, system string, messages []Message) (<-chan StreamChunk, error)
}
```

s02 原样保留这些类型，并加上「不断增长的消息历史」与一个 `FakeProvider`；s06 则填充
`tool_use` / `tool_result` 这两种块变体。

## Try It

```bash
cd agents/s01-minimum-chat-loop

# 选一个 provider 并导出它的 key。默认是 Anthropic。
export ANTHROPIC_API_KEY=sk-ant-...
go run . "explain a goroutine in one sentence"

# 任意 OpenAI 兼容后端，用 -provider 选择（deepseek/moonshot/qwen/groq/...）：
export DEEPSEEK_API_KEY=sk-...
go run . -provider deepseek "say hello"

# 离线、无需 API key —— 确定性保证写在测试里：
GOWORK=off go test -v ./...
```

期望输出形态：

```
$ go run . "explain a goroutine in one sentence"
A goroutine is a lightweight thread managed by the Go runtime that lets you
run a function concurrently with the rest of your program.

#（文本逐步流式输出，最后一个换行；退出码 0）
# go test → PASS，所有测试经 fakeProvider + httptest 离线运行
```

## Upstream Source Reading

在 Continue 里，对应机制是 `core/llm/index.ts` 中的 `BaseLLM.streamChat`。它做的远比
我们多 —— 消息编译、token 预算、prompt 日志、OpenAI-adapter 路由 —— 但内核相同：驱动一个
provider generator、累积进数组、逐个 `yield` 增量。我们的 `for chunk := range stream`
就是它 `for await ... yield` 的 Go 转写。

```upstream:core/llm/index.ts#L1188-L1210
    // Performance optimization: Use arrays instead of string concatenation.
    // String concatenation in loops creates new string objects for each operation,
    // which is O(n²) for n chunks. Arrays with push() are O(1) per operation,
    // making the total O(n). We join() only once at the end.
    const thinking: string[] = [];
    const completion: string[] = [];          // ← 我们的 strings.Builder
    let usage: Usage | undefined = undefined;
    let citations: null | string[] = null;

    try {
      if (this.templateMessages) {
        for await (const chunk of this._streamComplete(   // ← provider generator
          prompt,
          signal,                                          // ← 我们的 ctx
          completionOptions,
        )) {
          completion.push(chunk);                          // ← 累积
          interaction?.logItem({ kind: "chunk", chunk });  // （日志；s01 省略）
          yield { role: "assistant", content: chunk };     // ← 我们的 `out <- chunk`
        }
      } else {
        // 聊天分支：openAIAdapterStream(...) | this._streamChat(...)  (L1253-L1288)
```

**对照阅读要点**：

- **AsyncGenerator vs. 通道**：上游用 `yield` 产出，我们往通道里发送。
  `for await` ↔ `for ... range`；generator 返回 ↔ 关闭通道。
- **`AbortSignal` vs. `context.Context`**：穿进 `_streamComplete` 的那个 `signal`
  正是我们的 `ctx` —— 整条流共同遵守的唯一取消把手。
- **数组累积 vs. `strings.Builder`**：上游那条显式的 O(n²)→O(n) 注释，正是 `chat.go`
  用 builder 而非 `+=` 的原因。
- **我们砍掉了什么**：token 预算（`compileChatMessages`）、prompt 日志
  （`interaction.logItem`）、以及 templateMessages / OpenAI-adapter 的分支。教「流式
  原语」用不到它们；s02–s03 会重新引入 provider 路由与配置层。
- **故意保留的「正确但不完美」**：流若在没有显式 `message_stop`/`[DONE]` 的情况下结束，
  我们当作成功完成；上游更严格。这让 s01 对简陋的 fixture 更稳健。

**想读更多**：从 `core/llm/index.ts` 的 `BaseLLM.streamChat`（L1118）入手，跟着
`_streamChat` 进 `core/llm/llms/Anthropic.ts`（`handleResponse`，L265），再读
`core/llm/streamChat.ts` 的 `llmStreamChat`（L11）—— 那个把每个增量转发给 IDE 的消费者。
这条线就是 s01 → s02 的真实代码地图。

---

**下一节预告**：s02 把本节这个单一内联 provider 演化成真正的*提供方抽象* —— `LLM`
接口背后挂多个后端，再加一个离线 `FakeProvider`，而聊天循环本身保持不变。
