---
title: "s06 · 工具调用与执行"
chapter: 6
slug: s06-tool-calling
est_read_min: 12
---

# s06 · 工具调用与执行

> 教什么：模型"请求运行一个函数"是如何真正变成"运行代码并把结果喂回去"的——也就是
> 那个负责解析参数、按名字查找工具、执行它、并兜住每一种失败的派发器（`callTool`）。
> 它单独成章，是因为"解析 → 校验 → 派发 → 恢复"这条契约，正是把聊天循环变成
> **智能体（agent）循环**的关键。

---

## Problem

s05 让助手**信息更充分**了——`@codebase` 现在能检索到对的代码片段。但它仍然只会
**说话**。前面每一章的结尾都一样：模型流式输出文本，我们打印，结束。一个真正的编码
智能体必须能**动手**——读一个没人递给它的文件、列一个目录来给自己定位、跑一条命令再
读输出——然后带着学到的东西继续往下走。

模型不能直接碰你的文件系统；它能做的只是**发出一个请求**：一个 `tool_use` 块，说
"用 `{"filepath":"main.go"}` 调 `read_file`"。我们这边必须有代码来接住这个请求：弄清
它点的是哪个函数，把模型那串原始 JSON 字符串变成真正的参数，执行函数，再把结果作为
`tool_result` 递回去。而这每一步都带着"被攻击者塑形"的味道：工具名由模型挑（它能幻觉
出一个不存在的）、JSON 由模型写（它能写崩）、参数由模型选（它能漏掉必填项）、工具本身
也能在运行时失败。只要其中任何一环让循环崩掉，这个智能体就是脆的。本章构建的就是那个
让它变**健壮**的派发器。

## Solution

把工具层建模成三个小部件：一个 **`Tool` 接口**（`Schema()` 向模型声明名字+参数 schema；
`Call()` 执行它）、一个把名字映射到 `Tool` 的**注册表（registry）**、以及一个为单次
`tool_use` 调用把它们串起来的 **`callTool` 派发器**。所有的"小心翼翼"都住在派发器里——
它负责解析、校验、查找、执行，而且**绝不让任何失败以 panic 的形式逃逸出去**。

三个关键决策：

1. **失败的工具调用是数据，不是异常。** `callTool` 返回
   `ToolResult{ContextItems, ErrorMessage}`——从不返回 Go 的 `error`。坏 JSON、缺参数、
   未知工具、运行时失败：全都变成 `ErrorMessage`，于是 agent 循环可以把"它失败了，因为
   X"喂回给模型，让它重试。这条"恢复并继续"的契约，正是智能体和崩溃之间的分界线。
2. **解析尽力而为；校验由 schema 驱动。** `safeParseArgs` 从不抛错——坏 JSON 产出一个空
   map，这个空 map 接着流进对 `required` 字段的检查，于是得到一句精确的"缺少参数 X"，
   而不是一句原始的 JSON 语法错误。
3. **注册表是 map，不是 switch。** 上游用手写的 `switch (functionName)` 来派发；我们用
   `map[string]Tool`。加一个工具变成"注册一个值"——派发器一行不改（开闭原则），而且用户的
   工具只要注册同名就能盖掉内置工具。

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  模型发出       ToolCall{Name, Arguments:"{...}"}              │
│        │                                                       │
│        ▼                                                       │
│   callTool ──(1) safeParseArgs──▶ map[string]any              │
│        │   ──(2) reg.Get(name) ──▶ Tool | 未找到 ──▶ err      │
│        │   ──(3) validateArgs ───▶ required 齐全? ──▶ err     │
│        │   ──(4) tool.Call(ctx, args) ─▶ items | 运行时 err   │
│        ▼                                                       │
│   ToolResult{ContextItems | ErrorMessage}                     │
│        │                                                       │
│        ▼                                                       │
│   ToolResultBlock ──▶ {type:tool_result, tool_use_id, body}   │
│        │                                                       │
│        ▼   追加进对话，循环继续                                │
└──────────────────────────────────────────────────────────────┘
```

核心派发器（节选自 [`agents/s06-tool-calling/calltool.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s06-tool-calling/calltool.go)）：

```go
func callTool(ctx context.Context, reg *Registry, call ToolCall) ToolResult {
	// (1) 解析原始字符串。从不失败：最坏也只是一个空 map。
	args := safeParseArgs(call.Arguments)

	// (3) 解析出工具。幻觉出来的名字是错误，不是 panic。
	tool, ok := reg.Get(call.Name)
	if !ok {
		return ToolResult{ErrorMessage: fmt.Sprintf("tool %q not found", call.Name)}
	}

	// (2) 按 schema 的 "required" 列表校验参数。
	if err := validateArgs(tool.Schema(), args); err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}

	// (4)+(5) 执行它；运行时错误变成 error message，items 为空。
	items, err := tool.Call(ctx, args)
	if err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}
	return ToolResult{ContextItems: items}
}
```

**四个非显然之处**：

1. **`callTool` 不返回 `error`。** 签名就是 `ToolResult`，没别的。这是刻意的：在 agent
   循环里，工具失败是模型要去**恢复**的**正常路径**，所以它必须是可检视的数据
   （`ErrorMessage`），而不是一个会把循环卷走的控制流异常。
2. **查找发生在校验之前。** 我们先解析出工具，因为校验需要工具的
   `Schema().InputSchema["required"]`——不知道适用的是哪个工具的契约，就没法检查必填参数。
3. **`safeParseArgs` 是故意吞掉 JSON 错误的。** 对坏输入返回 `{}` 不是马虎——它把控制权
   交给了 `validateArgs`，后者知道 schema，能说出"缺少必填参数 `filepath`"，这对模型来说
   远比"意外的 token"更可操作。
4. **结果被重新包回一个 `tool_result` 块。** `ToolResultBlock` 通过 `tool_use_id` 把输出
   和发起的那个 `tool_use` 关联起来，于是当对话变长时，模型清楚每条结果回答的是哪次调用。

## What Changed (vs. s05)

```diff
- // s05：循环止于文本。Search 返回我们打印的 ContextItem。
- items := ix.Search(ctx, query, k)
- for _, it := range items { fmt.Println(it.Content) }

+ // s06：模型可以请求"运行"某个东西，我们运行它并把结果喂回去。
+ type Tool interface {
+ 	Schema() ToolSchema
+ 	Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error)
+ }
+ func callTool(ctx, reg, call ToolCall) ToolResult { /* 解析→查找→校验→执行 */ }
+ block := ToolResultBlock(call, callTool(ctx, reg, call)) // 追加，然后再次循环
```

语义上的转变：s05（以及它之前的每一章）把模型输出当作一个回合的**结尾**。s06 把一个
`tool_use` 块当作一个回合的**中段**——模型说话，我们执行，结果变成新的输入，模型再说话。
这个循环就是 agent 循环。`ContextItem` 在这里重新出现，但现在它是工具**动手产出**的东西，
而不是 provider **读取检索**来的东西。

## Try It

```bash
cd agents/s06-tool-calling

# 对一个自包含的样例目录派发一组脚本化的 tool_use 调用。
go run .

# 把工具指向一个真实工作区（read_file / ls / run_terminal_command
# 都会在 -root 下解析相对路径）。
go run . -root .

# 测试（注册表派发、参数解析、未知工具、缺参数、结果形态）。
go test -v ./...
```

期望输出形态：

```
== registered tools ==
- ls: List files and folders in a given directory.
- read_file: Read the full contents of an existing file.
- run_terminal_command: Run a terminal command in the workspace directory and return its output.

== dispatch ==
[call_2] read_file -> ok
  tool_use_id=call_2
  hello, tools
[call_4] make_coffee -> error
  tool_use_id=call_4
  Error: tool "make_coffee" not found
[call_5] read_file -> error
  tool_use_id=call_5
  Error: missing required argument "filepath" for tool "read_file"
```

那两行 `error` 才是重点：一个幻觉出来的工具和一个缺失的参数，都产出**错误 tool_result**，
而不是崩溃。

## Upstream Source Reading

Continue 的派发器是 `core/tools/callTool.ts`。两个函数要紧：`callBuiltInTool`（L187）是
名字→实现的 `switch`，`callTool`（L235）是把它包进"解析+兜底"契约的编排器。和我们版本
最大的差别：上游还会把带 `uri` 的工具路由到 HTTP/MCP 服务器（`callToolFromUri`）——这条
分支我们留空，因为它正是 s10 的全部主题。

```upstream:core/tools/callTool.ts#L235-L280
// Handles calls for core/non-client tools
// Returns an error context item if the tool call fails   ← 失败是“数据”
export async function callTool(
  tool: Tool,
  toolCall: ToolCall,
  extras: ToolExtras,
): Promise<{
  contextItems: ContextItem[];
  errorMessage: string | undefined;   // ← 对应我们的 ToolResult.ErrorMessage
  errorReason?: ContinueErrorReason;
  mcpUiState?: McpUiState;
}> {
  try {
    const args = safeParseToolCallArgs(toolCall);          // (1) 尽力而为地解析
    const { contextItems, mcpUiState } = tool.uri
      ? await callToolFromUri(tool.uri, args, extras)      // (2a) HTTP/MCP —— s10
      : {
          contextItems: await callBuiltInTool(             // (2b) 按名字派发内置工具
            tool.function.name, args, extras,
          ),
        };
    if (tool.faviconUrl) {                                 // (3) 装饰性图标 —— 我们丢掉
      contextItems.forEach((item) => { item.icon = tool.faviconUrl; });
    }
    return { contextItems, errorMessage: undefined, mcpUiState };
  } catch (e) {
    // (4) 那个 catch：坏 JSON、缺参数、未知工具、运行时失败 —— 全都落到这里，变成
    //     errorMessage。循环永不崩溃。
    let errorMessage = `${e}`;
    let errorReason: ContinueErrorReason | undefined;
    if (e instanceof ContinueError) { errorMessage = e.message; errorReason = e.reason; }
    else if (e instanceof Error) { errorMessage = e.message; }
    return { contextItems: [], errorMessage, errorReason };
  }
}
```

**对照阅读要点**：

- **两边失败都是返回值**：上游的 `{ contextItems: [], errorMessage }` 正是我们的
  `ToolResult{ErrorMessage: ...}`。两者都不会从派发器里抛出去，因为 agent 循环天生就是
  用来对错误做出反应的。
- **`switch` vs map**：上游的 `callBuiltInTool` 是一个有约 16 个 case 的
  `switch (functionName)`，`default` 抛 "not found"。我们用注册表 map，它的 key 缺失分支
  就是同样的 "not found"——但加工具永远不动派发器。
- **`uri` 分支就是 s10**：`tool.uri ? callToolFromUri(...)` 是 MCP 和 HTTP 工具路由到远端
  服务器的地方。我们刻意省略它；把它点亮正是 s10 做的事，而且复用的就是这同一个
  `callTool`。
- **被我们压平的 typed `errorReason`**：上游在 message 旁边还带一个 `ContinueErrorReason`
  枚举（如 `FileNotFound`）；我们只留字符串，因为我们的恢复故事是"告诉模型"，而那只需要
  散文即可。
- **参数校验上游是分散的**：上游没有集中的 `validateArgs`——每个实现各自调
  `getStringArg`/`getNumberArg`，缺/空参数就抛。我们把"在不在？"那一半提到一处由 schema
  驱动的检查里，让每个工具更短、消息更统一；而"类型对不对"那一半仍按参数逐个判断，和上游
  一致。

**想读更多**：从 `core/tools/callTool.ts` 的 `callTool`（L235）入手，跟着
`safeParseToolCallArgs` 进 `core/tools/parseArgs.ts`，再读 `core/tools/builtIn.ts` 的
`BuiltInToolNames` 枚举，以及一对 definition+implementation，比如
`definitions/readFile.ts` + `implementations/readFile.ts`。最后，`callToolFromUri`
（L67）是通往 s10 的门。这条线就是 s06 → s10 的真实代码地图。

---

**下一节预告**：s07 把这套派发思路用到另一个触发器上——不是模型发出 `tool_use`，而是
**用户**敲一条 `/command`，由一个斜杠命令注册表先组装出一个模板化的提示词，再交回给聊天
循环。
