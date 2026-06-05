# s10 · MCP integration & tool routing / MCP 集成与工具路由

> A dependency-free slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> Model Context Protocol layer: a minimal MCP client speaks JSON-RPC 2.0 to a
> server — `initialize`, `tools/list`, `tools/call` — discovers the server's
> tools, maps them into the local `ToolSchema`/`Tool` shape, and merges them into
> the tool registry. Demonstrated against a FAKE in-process MCP server, so the
> whole client↔server protocol runs in one process with zero network.
>
> continue MCP 层的零依赖切片：一个最小 MCP 客户端用 JSON-RPC 2.0 和服务器对话
> ——`initialize`、`tools/list`、`tools/call`——发现服务器的工具、把它们映射成
> 本地的 `ToolSchema`/`Tool` 形状，再合并进工具注册表。对着一个**假的**进程内
> MCP 服务器演示，于是整个客户端↔服务器协议在单进程内跑、零网络。

---

## What this teaches / 教什么

**EN** — How an LLM agent reaches *external* tools. Some tools are not local Go
functions (s06) — they live on an MCP server behind a protocol. continue connects
to such servers, asks each one "what tools do you have?", and folds the answers
into the same registry the model sees; when the model picks one, the call is
routed over JSON-RPC to the owning server. We build the client side as three
round trips: `Initialize` (handshake), `ListTools` (discover → map into
`ToolSchema`), and `CallTool` (invoke → return `ContextItem`s). A one-method
`Transport` interface hides "how bytes reach the server", and `MergeMCPTools`
performs discover-and-merge end to end. The remote tool is wrapped as an
`mcpTool` that satisfies the *same* `Tool` interface as a built-in, so the
dispatcher never knows the difference.

**ZH** — LLM agent 如何够到*外部*工具。有些工具不是本地 Go 函数（s06）——它们
活在协议背后的 MCP 服务器上。continue 连接这些服务器、逐个问「你有哪些工具？」、
把答案折进模型看到的同一个注册表；模型选中某个后，调用经 JSON-RPC 路由到拥有它
的服务器。我们把客户端实现为三次往返：`Initialize`（握手）、`ListTools`（发现
→ 映射成 `ToolSchema`）、`CallTool`（调用 → 返回 `ContextItem`）。一个单方法的
`Transport` 接口隐藏「字节如何到达服务器」，`MergeMCPTools` 端到端完成「发现并
合并」。远程工具被包装成 `mcpTool`，满足与内置工具*相同*的 `Tool` 接口，于是
分发器永远不知道两者的区别。

> **Fidelity gap.** Real continue speaks MCP through the official
> `@modelcontextprotocol/sdk` Client over four transports (stdio, SSE,
> streamable-HTTP, websocket) with OAuth, timeouts, capability negotiation, and
> resources/prompts/notifications (see `core/context/mcp/MCPConnection.ts`). We
> keep the *shape* — `initialize → list → call` over JSON-RPC 2.0 — but the only
> transport is an in-process Go path (`inProcTransport`), and only `tools/list` +
> `tools/call` are implemented. See the `FIDELITY GAP` note atop `provider.go`.
>
> **保真度差距。** 真实 continue 用官方 `@modelcontextprotocol/sdk` 客户端、经四种
> 传输（stdio、SSE、streamable-HTTP、websocket），带 OAuth、超时、能力协商，以及
> 资源/提示/通知（见 `core/context/mcp/MCPConnection.ts`）。我们保留*形状*——
> JSON-RPC 2.0 上的 `initialize → list → call`——但唯一的传输是进程内路径
> （`inProcTransport`），且只实现 `tools/list` + `tools/call`。详见 `provider.go`
> 顶部的 `FIDELITY GAP` 注释。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types (`ToolSchema`, `Tool`, `ContextItem`) + the `Registry` and `MergeMCPTools`'s target |
| `mcp.go` | JSON-RPC 2.0 wire types; the `Transport` interface; `McpClient` with `Initialize` / `ListTools` (→ `[]ToolSchema`) / `CallTool`; the `mcpTool` adapter + `MergeMCPTools` |
| `fakeserver.go` | `FakeMCPServer` (in-process MCP server: `echo` + `add` tools) and `inProcTransport` (serializes the JSON-RPC round trip in-process) |
| `main.go` | Demo: stand up the fake server, merge its tools, list the surface, call `echo` and `add` |
| `mcp_test.go` | 8 tests — handshake, list→`ToolSchema`, call→result, unknown method, malformed request, tool-level error, merge, cancellation |
| `testdata/expected.txt` | Reproducible output shape for `go run .` |

## Run it / 运行

```bash
cd agents/s10-mcp-integration

# Connect to the in-process MCP server, discover + merge its tools, call two.
# No API key, no network, no subprocess.
go run .

# Tests: fully offline (the in-process transport, no sockets).
GOWORK=off go test -count=1 ./...
```

Expected output / 期望输出:

```
connected to MCP server "demo-fs", discovered 2 tools
registry now exposes:
  - add: Add two numbers and return the sum.
  - echo: Echo the provided text back to the caller.
call "echo" -> hello from MCP over JSON-RPC
call "add" -> 5
```

## Upstream / 上游

- `core/context/mcp/MCPConnection.ts` — `connectClient` (L122) connects a
  transport, then discovers capabilities and calls `listResources` /
  `listTools` / `listPrompts` (L289-357). Our `Initialize` + `ListTools` mirror
  this.
- `core/context/mcp/MCPManagerSingleton.ts` — `connections: Map<string, MCPConnection>`
  (L10) pools one connection per server id.
- `core/tools/callTool.ts` — `encodeMCPToolUri`/`decodeMCPToolUri` (L52-65) and
  `callToolFromUri` (L67-185) route an `mcp://id/tool` call to the owning
  connection. Our `mcpTool.Call` mirrors the `mcp:` arm.

See `docs/{zh,en}/s10-mcp-integration.md` for the six-section walkthrough and
`upstream-readings/s10-mcp-integration.ts` for the annotated source.
