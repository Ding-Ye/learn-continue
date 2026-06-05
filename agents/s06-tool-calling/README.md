# s06 · Tool calling & execution / 工具调用与执行

> A dependency-free slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> tool-calling layer: a `Tool` interface, a name→tool registry, and a `callTool`
> dispatcher that parses the model's raw args, validates them against the tool's
> schema, runs the tool, and catches every failure as data — turning a chat loop
> into an agent loop. Three built-ins: `read_file`, `ls`, `run_terminal_command`.
>
> continue 工具调用层的零依赖切片：一个 `Tool` 接口、一个「名字→工具」注册表，以及
> 一个 `callTool` 派发器 —— 解析模型的原始参数、按工具 schema 校验、执行工具、并把每一种
> 失败都当作数据兜住，从而把聊天循环变成智能体循环。三个内置工具：`read_file`、`ls`、
> `run_terminal_command`。

---

## What this teaches / 教什么

**EN** — How a model's `tool_use` request becomes running code and a result fed
back. The model can't touch your machine; it only emits a `ToolCall{Name,
Arguments}`. `callTool` is the bridge: (1) `safeParseArgs` turns the raw JSON
blob into a map (best-effort, never throws), (2) the `Registry` resolves the name
to a `Tool` (a hallucinated name is a graceful error), (3) `validateArgs` checks
the schema's `required` fields, (4) `tool.Call(ctx, args)` runs it, and the result
— success *or* failure — is packaged into a `ToolResult` and then a `tool_result`
ContentBlock via `ToolResultBlock`. The load-bearing rule: **no step ever panics
or aborts the loop**; a failure becomes `ToolResult.ErrorMessage` so the model can
recover.

**ZH** — 模型的 `tool_use` 请求如何变成「运行代码并把结果喂回去」。模型碰不到你的机器；
它只能发出一个 `ToolCall{Name, Arguments}`。`callTool` 就是那座桥：(1) `safeParseArgs`
把原始 JSON 串变成 map（尽力而为，从不抛错），(2) `Registry` 把名字解析为 `Tool`（幻觉
出来的名字是一个优雅的错误），(3) `validateArgs` 检查 schema 的 `required` 字段，
(4) `tool.Call(ctx, args)` 执行它，结果 —— 无论成功还是失败 —— 都被打包成 `ToolResult`，
再经 `ToolResultBlock` 变成一个 `tool_result` ContentBlock。最关键的规则：**任何一步都
不会 panic 或中断循环**；失败变成 `ToolResult.ErrorMessage`，于是模型可以恢复。

> **Fidelity gap.** Real Continue routes `uri`-bearing tools to HTTP/MCP servers
> (`callToolFromUri` — that's s10), carries a typed `errorReason` enum, gates
> `run_terminal_command` behind a security policy, and has ~16 built-ins. We keep
> the dispatch *shape* (parse → lookup → validate → run → catch) but drop the uri
> branch, the policy layer, and the typed reason so `go test` runs offline. The
> path resolution here is a teaching sandbox, **not** a security boundary.
>
> **保真度差距。** 真实 Continue 会把带 `uri` 的工具路由到 HTTP/MCP 服务器
> （`callToolFromUri` —— 那是 s10），携带一个 typed `errorReason` 枚举，把
> `run_terminal_command` 关在安全策略后面，并有约 16 个内置工具。我们保留派发的*形状*
> （解析 → 查找 → 校验 → 执行 → 兜底），但丢掉 uri 分支、策略层和 typed reason，于是
> `go test` 离线运行。这里的路径解析是教学沙盒，**不是**安全边界。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types: `Tool`, `ToolSchema`, `ToolCall`, `ToolResult`, `ContextItem`, `ContentBlock` |
| `tools.go` | `Registry` (name→tool map) + the three built-ins (`ReadFileTool`, `LSTool`, `RunTerminalCommandTool`) |
| `calltool.go` | `callTool` dispatch, `safeParseArgs`, `validateArgs`, `ToolResultBlock`, typed arg accessors |
| `main.go` | CLI demo: dispatch scripted `tool_use` calls (incl. the error paths) and print each `tool_result` |
| `calltool_test.go` | Tests: dispatch+run, arg parse, unknown tool, missing arg, result shape (all `t.TempDir()`) |
| `testdata/expected.txt` | The demo's expected stdout shape |

## Run / 运行

```bash
cd agents/s06-tool-calling

# Dispatch a scripted set of tool_use calls against a self-contained sample dir.
# 对一个自包含的样例目录派发一组脚本化的 tool_use 调用。
go run .

# Point the tools at a real workspace (paths resolve under -root).
# 把工具指向真实工作区（路径在 -root 下解析）。
go run . -root .

# Tests / 测试
GOWORK=off go test -count=1 ./...
```

## Upstream / 上游

- `core/tools/callTool.ts` — `callTool` (L235-280, the parse-and-catch orchestrator),
  `callBuiltInTool` (L187-230, the name→impl switch).
- `core/tools/parseArgs.ts` — `safeParseToolCallArgs` (L3-25), `getStringArg` (L65).
- `core/tools/builtIn.ts` — `BuiltInToolNames` enum.
- `core/tools/{definitions,implementations}/{readFile,ls,runTerminalCommand}.ts` —
  the definition+implementation pairs each Go tool fuses into `Schema()` + `Call()`.

See [`docs/en/s06-tool-calling.md`](../../docs/en/s06-tool-calling.md) /
[`docs/zh/s06-tool-calling.md`](../../docs/zh/s06-tool-calling.md) for the full
walkthrough, and [`upstream-readings/s06-tool-calling.ts`](../../upstream-readings/s06-tool-calling.ts)
for the annotated source excerpt.
