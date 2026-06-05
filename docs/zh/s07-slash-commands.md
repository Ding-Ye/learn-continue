---
title: "s07 · 斜杠命令与提示词组装"
chapter: 7
slug: s07-slash-commands
est_read_min: 11
---

# s07 · 斜杠命令与提示词组装

> 教什么：`/command` 系统 —— `/edit`、`/commit` 和自定义命令为何是一个**提示词组装器的注册表**，而非写死的 `if`。一个 `Command` 接口、一个把 `/name` 解析到命令的 map 注册表、一个区分"命令 vs 聊天"的解析器，以及"只组装提示词"的命令与"组装并流式返回回复"的命令之间的区分。它单独成章，是因为这里正是 Continue 把模板化工作流变成一等、可被用户扩展的"动词"的地方。

---

## Problem / 问题

到 s06 为止，聊天循环已能调用工具并作为 agent 继续。但自由聊天和工具调用都从用户的原始话语出发。真实助手还会提供**动词**：`/edit "改成异步"`、`/commit`、`/share`、`/test`。每个动词都跑一套固定工作流 —— 拉进一些上下文、用任务专属的提示词模板包裹它、（有时）以特定方式驱动模型 —— 这与开放式对话是**不同**的。

朴素做法是在聊天处理器里加分支：`if line.startsWith("/edit") { … } else if "/commit" { … }`。它会像 s04 的上下文 `switch` 一样腐烂：每加一个命令都改同一个函数，分发器把"组装提示词"和"调用模型"缠在一起，用户没法不 fork 内核就加一个 `/standup`。Continue 的命令可以来自 JSON、提示词文件、规则块**以及** MCP 服务器 —— 几十个，很多是用户自定义的。本章的问题是：怎样让 `/name` 成为一个已注册、可组合的单元，使得新增一个命令只是一次 `Register` 调用（或几行 YAML），而非对分发器动手术？

## Solution / 解决方案

让每个命令实现**一个接口**、通过**一个注册表**解析 —— 就像 s04 的上下文提供方一样，只不过 provider *返回上下文*，而命令*组装提示词*（并可能流式返回回复）。一个 `Command` 暴露 `Name()`（`/` 句柄）、一个帮助字符串，以及唯一重要的方法 —— `Run(ctx, input, cctx) (<-chan StreamChunk, error)`。`ParseSlash` 从行里切出 `/name args`，并且关键地能报告"这不是命令"，让普通行落回聊天。`Dispatch` 解析命令名并运行它；未知的 `/name` 是一个干净的错误。

三个设计决策贯穿本章：

1. **注册表只依赖接口。** 加 `/share` 只需一个实现加一次 `Register` —— 分发路径永不改动。对扩展开放，对修改封闭。
2. **"只组装" vs "组装并调用"，藏在同一个签名后。** `/edit` 组装编辑提示词并**返回**它（调用模型是后续阶段的事）；`/commit` 组装提示词并**通过 LLM 流式返回**。两者都满足 `Run() -> <-chan StreamChunk`，所以调用方以相同方式消费它们 —— 单 chunk 流不过是 token 流的退化情形。
3. **声明式命令无需写 Go。** 来自配置的 `SlashCommand { name, description, prompt }` 经 `convertCustomCommand` 桥接成可运行命令，运行时插值 `{{input}}` / `{{context}}` —— 用户用 YAML 即可新增一个动词。

## How It Works / 工作原理

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  user line:  "/edit make add variadic"                       │
│        │                                                      │
│        ▼  ParseSlash         ("edit", "make add variadic", ok)│
│        │   └─ 非 "/"? → ok=false → 落回聊天 (s01)            │
│        ▼  Registry.Resolve(name)   (map[string]Command)      │
│   /edit ───► EditCommand.Run(input, cctx)                    │
│        │        组装: [上下文 item] + 指令框 + input          │
│        ▼                                                      │
│   <-chan StreamChunk ──► drain ──► stdout                     │
│   (/commit 的 Run 把 llm.StreamChat 的同一条 channel 流出来)  │
└──────────────────────────────────────────────────────────────┘
```

核心约 40 行（节选自 [`agents/s07-slash-commands/slash.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s07-slash-commands/slash.go)）：

```go
// ParseSlash 把用户行切成命令名和参数。只有当行以 "/" 开头时才识别为斜杠命令。
func ParseSlash(line string) (name, input string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "/") {
		return "", line, false // 不是命令 —— 调用方把它当聊天流出去
	}
	body := strings.TrimPrefix(trimmed, "/")
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		name, input = body[:i], strings.TrimSpace(body[i+1:])
	} else {
		name = body
	}
	if name == "" {
		return "", line, false // 光一个 "/" 不是命令
	}
	return name, input, true
}

// Dispatch 是 streamChat.ts legacy 斜杠命令分支的 Go 镜像：
// 解析、解析命令、运行；未知的 "/name" 是干净的错误，而非 panic。
func (r *Registry) Dispatch(ctx context.Context, line string, cctx CommandContext) (out <-chan StreamChunk, ok bool, err error) {
	name, input, isSlash := ParseSlash(line)
	if !isSlash {
		return nil, false, nil // 调用方把它当普通聊天轮次流出去
	}
	cmd, found := r.Resolve(name)
	if !found {
		return nil, true, fmt.Errorf("unknown slash command /%s (try /help)", name)
	}
	cctx.Input = input
	ch, runErr := cmd.Run(ctx, input, cctx)
	return ch, true, runErr
}
```

**四个非显然之处**：

1. **`Dispatch` 返回三个值是有原因的。** `(ch, ok, err)`：`ok=false` 表示"不是斜杠形状 —— 去把它当聊天流出去"（上游的 `else` 分支）；`ok=true` 带 `err` 表示"它**是**命令但未知/失败"。把这两者合并就会丢掉分发器所需的区分。
2. **"只组装"就是一个单元素流。** `/edit` 返回 `streamString(prompt)` —— 一条只有一个 chunk 然后关闭的 channel。调用方的 `drain` 循环分辨不出它和 `/commit` 的实时 token 流，而这正是要点：一个消费者，两种生产者。
3. **开头的斜杠只在边界处剥一次。** `Register` 和 `Resolve` 都 `TrimPrefix(name, "/")`，所以一个命令可以叫 `"edit"` 也可以叫 `"/edit"`，YAML 路径（`/summarize`）也能直接用 —— 对应 `convertCustomCommandToSlashCommand` 的 `name.substring(1)`。
4. **上下文 item 拼在指令**之前**。** `renderContext` 在任务框之前为每个 item 发出一个 `// Name — Description` 块，所以模型编辑的是真实代码，而非对代码的描述 —— 与 s04 产出的带出处块同一形状。

## What Changed / 与 s06 的变化

s06 把聊天循环变成了能执行工具的 *agent* 循环。s07 在循环**之前**加了一个兄弟入口：`/name` 行被拦截、组装成任务专属的提示词、然后运行 —— 只有到那时（对"组装并调用"的命令）它才抵达模型。

```diff
  // s06：每一行都作为原始 user 消息进 agent 循环。
- messages := []Message{ textMessage("user", line) }
- stream, _ := agent.Run(ctx, messages)   // 工具调用循环

  // s07："/name" 行先是一个已注册的命令；普通行仍走聊天。
+ reg := NewRegistry()
+ reg.Register(EditCommand{})              // 只组装
+ reg.Register(CommitCommand{})            // 组装并调用（流式）
+ reg.Register(convertCustomCommand(spec, llm)) // YAML 定义，无需 Go
+ ch, isSlash, err := reg.Dispatch(ctx, line, cctx)
+ if !isSlash {                            // 不是命令 → s01 自由聊天路径
+     ch, _ = llm.StreamChat(ctx, []Message{textMessage("user", line)})
+ }
+ drain(ch)
```

新词汇是 `Command`（契约）、`Registry`（发现）、`ParseSlash`/`Dispatch`（分叉），以及由 `convertCustomCommand` 桥接的声明式 `SlashCommand`。语义上：输入不再**一律**是聊天轮次 —— 它先被检查是否为命令动词，而命令在（可选地）调用模型之前，会用上下文加参数组装自己的提示词。这一层复用了 s04 的上下文 item 与 s02 的 provider，却不导入它们中的任何一个。

## Try It / 动手试一试

```bash
cd agents/s07-slash-commands

# 列出已注册的命令。
go run . -list

# 只组装：/edit 打印它组装出的编辑提示词（不调用模型）。
echo '/edit make add variadic' | go run .

# 组装并调用：/commit 组装提示词并流式返回回复。
echo '/commit' | go run .

# 一个自定义的、YAML 风格的命令 —— 在配置里定义，每个命令无需写 Go。
echo '/summarize the quick brown fox' | go run .

# 不是斜杠命令 → 该行作为普通聊天流出来。
echo 'hello there friend' | go run .

# 测试（离线、自洽 —— FakeProvider 回显组装出的提示词）：
go test -v ./...
```

期望输出形态：

```
$ echo '/edit make add variadic' | go run .
// main.go — the current file
```go
func add(a, b int) int { return a + b }
```

Rewrite the code above to satisfy this request, and reply with only the new code:
make add variadic
```

`/commit`、`/summarize` 以及任何非斜杠行都经离线 `FakeProvider` 流出（前缀 `echo:`）；真实 provider 会流式返回一段回复。未知的 `/name` 会向 stderr 打印 `error: unknown slash command /nope (try /help)`，且 REPL 继续运行。退出码 0；无需 API key。

## Upstream Source Reading / 上游源码阅读

Continue 的斜杠命令层由三个小部件组成。`convertCustomCommandToSlashCommand`（`core/commands/slash/customSlashCommand.ts`）归一化一个声明式命令 —— 它唯一的逻辑就是剥掉开头的 `/`。分发**分支**位于 `llmStreamChat` 内部（`core/llm/streamChat.ts`）：它按名字解析命令、调用其 `run({ input, llm, contextItems, … })` 异步生成器、并把每个 delta 重新 yield 成 assistant chunk —— 而 `else` 那支就是普通聊天。内置命令（`built-in-legacy/cmd.ts`、`commit.ts`、`share.ts`）就是可运行的 `{ name, description, run }` 对象。最大的差别：上游把 `run` 建模为异步生成器，并穿入一个 `AbortSignal` 加一个庞大的 `extras` 包；我们把它建模为 `Run(ctx, input, cctx) -> <-chan StreamChunk`，只保留三个能讲清思想的依赖。

```upstream:core/llm/streamChat.ts#L54-L115
if (legacySlashCommandData) {
  const { command, contextItems, historyIndex, input, selectedCode } =
    legacySlashCommandData;

  // 解析 "/name" → 命令（线性 .find()；我们用 map 做 O(1)）。
  const slashCommand = config.slashCommands?.find(
    (sc) => sc.name === command.name,
  );
  if (!slashCommand) {
    throw new Error(`Unknown slash command ${command.name}`); // 干净的错误
  }
  if (!slashCommand.run) {
    throw new Error(`Slash command not found`);
  }

  // 把依赖包交给命令，然后驱动它的生成器。
  // 我们的 CommandContext 从这份清单里保留 Input、ContextItems、LLM。
  const gen = slashCommand.run({
    input,          // "/name" 之后的文本
    history: messages,
    llm: model,     // 命令可以通过它流式返回
    contextItems,   // 拼进组装出的提示词（s04 的产出）
    params: command.params,
    ide,
    selectedCode,
    config,
    completionOptions,
    abortController, // 取消 → 我们的 ctx context.Context
  });

  // 把每个 delta 重新 yield 成 assistant chunk == 我们在 channel 上的 drain()。
  let next = await gen.next();
  while (!next.done) {
    if (abortController.signal.aborted) break;
    if (next.value) {
      yield { role: "assistant", content: next.value };
    }
    next = await gen.next();
  }
  return next.value;
} else {
  // ELSE：不是命令 → 普通聊天（s01 路径）。我们的 ParseSlash 在这里返回
  // ok=false，调用方转而把原始行流出去。
  const gen = model.streamChat(messages, abortController.signal, completionOptions);
  // … 重新 yield chunk（省略）…
}
```

**对照阅读要点**：

- **上游的分发是一个*分支*，不是一个方法。** 斜杠命令分叉内联在 `llmStreamChat` 里。我们把它抽成 `Registry.Dispatch`，让解析器、注册表、分叉都能被独立测试 —— 同样的控制流，更好的接缝。
- **`run` 是异步生成器；我们用 channel。** 上游 `yield` 字符串/delta，循环再把它们 yield 出去；我们的 `Run` 返回 `<-chan StreamChunk`，`drain` 在其上 range。这就是 s01 里记下的 AsyncGenerator→channel 决策。
- **我们裁掉的 `extras` 包。** 上游交给 `run` 十多个字段（`ide`、`selectedCode`、`params`、`fetch`、`addContextItem`…）。我们的 `CommandContext` 只保留 `Input`、`ContextItems`、`LLM` —— 一个教学命令真正会用到的三个；其余都是 IDE 管线。
- **"只组装"就是上游的 `cmd`/`commit` 减去模型调用。** `built-in-legacy/cmd.ts` 组装提示词**并**流式（`llm.streamComplete`）。我们的 `/commit` 对应它；我们的 `/edit` 故意停在组装出的提示词处，因为应用编辑是 s09 的事 —— 一个干净的"正确但不完整"的取舍。
- **未知命令两边都是干净的错误。** 上游 `throw new Error("Unknown slash command …")`；我们返回 `fmt.Errorf("unknown slash command /%s …")` 并让 REPL 继续运行。两者都不 panic —— 一个坏动词不能杀掉会话。

**想读更多**：从 `core/commands/slash/customSlashCommand.ts` 的 `convertCustomCommandToSlashCommand` 入手，跟着解析出的命令进 `core/llm/streamChat.ts` 的分发分支（L54），再读一个可运行的内置命令如 `core/commands/slash/built-in-legacy/cmd.ts`。最后扫一眼 `mcpSlashCommand.ts`，看一个源自服务器的命令。这条线就是 s07 → s09（编辑应用）→ s10（MCP）的真实代码地图。

---

**下一节预告**：s08 离开聊天，进入自动补全路径 —— 一个由前缀**和**后缀构建的中间填充（FIM）提示词，配一条流式过滤流水线，而非组装出的聊天轮次。
