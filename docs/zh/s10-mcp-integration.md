---
title: "s10 · MCP 集成与工具路由"
chapter: 10
slug: s10-mcp-integration
est_read_min: 13
---

# s10 · MCP 集成与工具路由

> 教什么：agent 如何够到活在*进程外*、在 Model Context Protocol（MCP）服务器上的
> 工具。我们用 JSON-RPC 2.0 搭一个最小 MCP 客户端 —— `initialize`、`tools/list`、
> `tools/call` —— 发现一个服务器的工具，再合并进本地注册表。它单独成章（也为整个
> 课程收尾），因为这是最进阶的集成：工具不再是我们自己拥有的 Go 代码，而是协议背后
> 的一个远程端点。

---

## Problem

s06 给了 agent 一个工具注册表，但每个工具都是我们自己写、自己编译进去的本地 Go
函数。这个天花板很低：真正有意思的工具 —— 一家公司的内部搜索、一个数据库网关、一个
设计系统服务器 —— 属于*别的团队*、跑在*别的进程*里。你不可能每次有人想加个能力就
fork 一遍 agent，更不可能把别人的代码链接进你的二进制。

所以 agent 需要一种办法，去发现并调用它从没见过、由它不掌控的服务器拥有、双方事先
约定好协议的工具。那个协议就是 MCP，而它底下是朴素的 JSON-RPC 2.0。这一章要解决的
痛点：**给定一个到 MCP 服务器的连接，弄清它提供哪些工具、把它们当作本地工具一样
advertise 给模型、再把模型的调用路由回服务器** —— 而分发器、注册表、模型三者都不知道
有些工具是远程的。

## Solution

把 MCP 看成三次请求/响应往返加一个接缝。三次往返：`initialize`（握手，双方各报自己的
协议版本）、`tools/list`（服务器把它的工具以 JSON 返回）、`tools/call`（按名字调用
一个）。接缝是一个只有 `Send` 一个方法的 `Transport` 接口 —— 它隐藏字节走的是 stdio、
HTTP、还是（在我们的密封测试里）进程内通道。发现以*把*每个远程工具*映射*成模型已经
消费的同一个 `ToolSchema` 收尾，于是从那一刻起，远程工具和内置工具无从区分。

三个关键决策：

1. **JSON-RPC 2.0，精确建模。** 请求是 `{jsonrpc, id, method, params}`；响应是
   `{jsonrpc, id, result}` *或* `{jsonrpc, id, error}`。是 `id`（而非到达顺序）把它们
   关联起来。我们对两种信封都建模，并把往返集中在一个 `call` 方法里，于是 id 管理和
   「错误 vs 结果」的判别只写一次。
2. **测试唯一伪造的就是传输层。** `McpClient` 只依赖 `Transport` 接口、别无其他。上游
   那是经 stdio 的子进程；这里是 `inProcTransport`，它仍然把请求*序列化*成 JSON 再
   读回 —— 于是字节走了一趟真实往返，一个畸形请求会产生真正的 `-32700` 解析错误，而
   不是空操作。
3. **远程工具满足本地 `Tool` 接口。** `mcpTool` 包住一个发现到的 schema 加上 client，
   它的 `Call` 经 JSON-RPC 转发。注册表把它和内置工具并排放着；分发器调用 `Tool.Call`，
   永远学不到谁是谁。这个多态就是全部回报。

## How It Works

```ascii-anim frames=2
┌────────────────────────────────────────────────────────────────┐
│  客户端 (McpClient)                  服务器 (FakeMCPServer)      │
│                                                                  │
│  Initialize ──── {id:1, "initialize"} ───────▶  握手            │
│             ◀─── {id:1, result:{version}} ────                   │
│                                                                  │
│  ListTools  ──── {id:2, "tools/list"} ───────▶  catalog()       │
│             ◀─── {id:2, result:{tools[]}} ────                   │
│                  │ 逐个映射 → ToolSchema                         │
│                  ▼ Registry.Register(mcpTool)                    │
│                                                                  │
│  CallTool   ──── {id:3, "tools/call",  ──────▶  运行工具        │
│                   name,arguments} ────────────                   │
│             ◀─── {id:3, result:{content[]}} ─  (或 error)       │
│                  │ content[] → []ContextItem                     │
│  未知方法 ───────────────────────────────────▶ -32601 错误     │
└────────────────────────────────────────────────────────────────┘
```

核心往返 + 调用路径（节选自 [`agents/s10-mcp-integration/mcp.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/mcp/MCPConnection.ts)）：

```go
// call 是 JSON-RPC 往返唯一发生的地方：盖上下一个 id、发送，再在把 Result 交回前
// 校验信封（id 匹配、无错误）。
func (c *McpClient) call(ctx context.Context, method string, params map[string]interface{}) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID

	resp, err := c.transport.Send(ctx, JSONRPCRequest{
		JSONRPC: jsonRPCVersion, ID: id, Method: method, Params: params,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp %q transport error: %w", method, err)
	}
	if resp.Error != nil { // 一个 JSON-RPC error 对象就是真正的失败
		return nil, fmt.Errorf("mcp %q rpc error %d: %s", method, resp.Error.Code, resp.Error.Message)
	}
	if resp.ID != id { // id 必须和我们发出的一致，否则就是接错了线
		return nil, fmt.Errorf("mcp %q id mismatch: sent %d got %d", method, id, resp.ID)
	}
	return resp.Result, nil
}

// CallTool 调用一个工具、把它的输出作为 ContextItem 返回。两种失败模式被严格区分：
// JSON-RPC 错误（在 call 里处理）vs. isError:true —— 工具跑了但失败了 —— 后者我们
// 转成 Go error。
func (c *McpClient) CallTool(ctx context.Context, name string, args map[string]interface{}) ([]ContextItem, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]interface{}{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcp tools/call %q: bad result: %w", name, err)
	}
	if res.IsError { // 服务器跑了工具、工具报告失败
		return nil, fmt.Errorf("mcp tool %q failed: %s", name, joinTextContent(res.Content))
	}
	items := make([]ContextItem, 0, len(res.Content))
	for _, ct := range res.Content {
		if ct.Type == "text" {
			items = append(items, ContextItem{Name: c.serverID + "/" + name, Description: "MCP tool output", Content: ct.Text})
		} else { // 不支持的内容类型要露出来，绝不静默丢弃
			items = append(items, ContextItem{Name: c.serverID + "/" + name, Description: "MCP item (unsupported type)", Content: fmt.Sprintf("[unsupported content type %q]", ct.Type)})
		}
	}
	return items, nil
}
```

**四个非显然之处**：

1. **`id` 是关联键，不是到达顺序。** JSON-RPC 允许乱序回复，所以 `call` 校验
   `resp.ID == id`，拒绝信任一个 id 对不上的负载。在同一时刻只有一个在途请求时这是
   双保险，但它正是一个真正并发的传输层所依赖的契约。
2. **两条不同的失败通道。** 一个 `-32601`/`-32700` JSON-RPC *error 对象*意味着调用
   本身失败（在 `call` 里处理）；一个 `isError:true` *结果*意味着工具跑了但失败了（在
   `CallTool` 里处理）。把它们合并就会丢掉「这服务器没这个方法」和「你要的文件不存在」
   之间的区别 —— 两者都现为 Go error，但原因不同。
3. **MCP→模型的改名发生在边界上。** 服务器返回 `inputSchema`；`ListTools`（未展示）
   把它拷进 `ToolSchema.InputSchema`（JSON 标签 `input_schema`）。这一个改名就是 MCP
   线缆与模型读取的 Anthropic 形状 schema 之间的全部翻译。
4. **不支持的内容要露出、不丢弃。** 一个非 `text` 的内容项会变成一条可见的说明，而非
   一个静默的空洞 —— 这对齐上游：对不支持的项类型，上游会 push 一条解释性 `ContextItem`
   而不是把它扔掉。

## What Changed

s09 把模型输出变成了结构化、可应用的编辑 —— 仍然完全本地。s10 改变了*工具住在哪里*：
注册表现在也持有在另一个进程、经 JSON-RPC 执行的工具。

```diff
 // s06/s09：每个工具都是本地 Go 函数，直接注册。
-reg.Register(&readFileTool{}) // Call() 在进程内跑 Go 代码

 // s10：发现一个远程服务器的工具并合并 —— 同一个注册表、同一个 Tool 接口，
 // 但 Call() 现在是一次 JSON-RPC 往返。
+client := NewMcpClient("demo-fs", transport) // transport 隐藏 stdio/HTTP/进程内
+n, err := MergeMCPTools(ctx, reg, client)     // initialize → tools/list → 注册
+// 每个注册进去的工具都是一个 *mcpTool，它的 Call() 经线缆转发：
+func (t *mcpTool) Call(ctx, input) ([]ContextItem, error) {
+    return t.client.CallTool(ctx, t.schema.Name, input) // 路由到服务器
+}
```

语义上的差别：在 s06 里 agent 的能力在编译期就固定了；在 s10 里它们在*连接*期才被
发现。`MergeMCPTools` 是新动词 —— 握手、列举、把每个远程工具包成 `mcpTool`、注册 ——
而因为 `mcpTool` 实现了同一个 `Tool` 接口，下游什么都不用改。agent 的工具面变得
开放无界，却无需 fork agent。

## Try It

```bash
cd agents/s10-mcp-integration

# 立起进程内 MCP 服务器、发现并合并它的工具、调用两个。
# 无需 API key、无网络、无子进程。
go run .

# 测试：经进程内传输完全离线（无 socket）。
GOWORK=off go test -v ./...
```

期望输出形态：

```
$ go run .
connected to MCP server "demo-fs", discovered 2 tools
registry now exposes:
  - add: Add two numbers and return the sum.
  - echo: Echo the provided text back to the caller.
call "echo" -> hello from MCP over JSON-RPC
call "add" -> 5

# 确定性：进程内服务器、无模型 → 每次输出一致，退出码 0。
# go test → PASS（8 个测试）：握手、list→ToolSchema、call→结果、
#   未知方法（-32601）、畸形请求（-32700）、工具级错误、合并进注册表、上下文取消。
```

## Upstream Source Reading

在 continue 里，一个 `MCPConnection` 包住官方 SDK 的 `Client`。`connectClient`（L122）
挑好传输并连上之后，它去发现服务器提供什么：读 `getServerCapabilities()`，然后对每个
存在的能力调用对应的 list 方法。下面这段（L289-357）就是那个发现块 —— 注意它的注释，
把每个 MCP 概念映射到一个 continue 概念：Resources → 上下文提供方、Tools → Tools、
Prompts → 斜杠命令。我们的 `ListTools` 就是其中的 `tools` 分支，我们的 `CallTool` 对应
`callTool.ts`（L67-185）里的 `mcp:` 路由。

```upstream:core/context/mcp/MCPConnection.ts#L289-L357
              const capabilities = this.client.getServerCapabilities();

              // Resources <—> Context Provider
              if (capabilities?.resources) {
                try {
                  const { resources } = await this.client.listResources(
                    {},
                    { signal: timeoutController.signal }, // 每个 list 调用都可中止
                  );
                  this.resources = resources;            // 缓存、作为上下文露出
                } catch (e) {
                  // 一个能力失败不会让整个连接失败
                  let errorMessage = `Error loading resources for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
                // resource templates 略 ...
              }

              // Tools <—> Tools  ← 我们的 ListTools 镜像这一分支
              if (capabilities?.tools) {
                try {
                  const { tools } = await this.client.listTools(
                    {},
                    { signal: timeoutController.signal },
                  );
                  this.tools = tools; // 每个 {name, description, inputSchema} → 我们的 ToolSchema
                } catch (e) {
                  let errorMessage = `Error loading tools for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
              }

              // Prompts <—> Slash commands
              if (capabilities?.prompts) {
                try {
                  const { prompts } = await this.client.listPrompts(
                    {},
                    { signal: timeoutController.signal },
                  );
                  this.prompts = prompts; // 成为用户可调用的 /命令
                } catch (e) {
                  let errorMessage = `Error loading prompts for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
              }
```

（永久链接：[`MCPConnection.ts#L289-L357`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/mcp/MCPConnection.ts#L289-L357)。）

**对照阅读要点**：

- **能力门控 vs. 总是调用**：上游只在 `capabilities?.tools` 置位时才调 `listTools`
  —— 它只索取服务器 advertise 过的东西。我们的 mini 跳过门控、总是调 `tools/list`
  （假服务器永远有工具）；我们用 `Initialize` 做的握手，正是一个更完整的客户端读取
  那些能力的地方。
- **三个 list 方法 vs. 一个**：上游发现资源、工具、*以及*提示（各自映射到不同的
  continue 子系统）。我们只实现 `tools/list` —— 资源和提示不在「路由工具调用」这一章
  的范围内。
- **逐能力的错误隔离**：上游捕获「列举某个能力失败」、记进 `this.errors`，然后继续。
  我们则让 `tools/list` 的错误从 `ListTools` 往外冒 —— 单方法时更简单的契约更清晰，
  测试也对它做断言。
- **传输层的边界 case**：上游真实传输会 spawn 一个子进程（`constructStdioTransport`，
  L556），命令缺失时会撞上 `spawn ENOENT`，它把那个变成友好的「装一下 CLI」提示。
  我们没有进程可 spawn，所以我们对应的边界 case 是「请求序列化不了」→ `-32700`，由
  `TestMalformedRequestError` 演练。
- **我们故意保留的「正确但不完美」**：我们持有单个 `McpClient`，而非一个
  `Map<id, connection>` 池（`MCPManagerSingleton`，L10）。对一个服务器来说这足够教
  路由了；`serverID` 字段就是一个多服务器池会用来做键的钩子，而 `callTool.ts` 的
  `decodeMCPToolUri`（L56）展示了那个 id 在真实路由器里从哪来。

**想读更多**：从 `core/context/mcp/MCPConnection.ts` 的 `connectClient`（L122）入手，
读上面这段发现块（L289-357），再跟着 `core/context/mcp/MCPManagerSingleton.ts` 的
`connections`（L10）和 `getConnection`（L49）看连接池化，最后落到
`core/tools/callTool.ts` 的 `callToolFromUri`（L67），它的 `mcp:` 分支（L87-113）解码
`mcp://id/tool`、找到连接、调用它。这条线 —— 连接 → 池化 → 路由 —— 就是 s10 的真实
源码地图。

---

**下一节预告**：这是核心主线的最后一章。收官的 `s_full-integration` 把 s01-s10 接成
一个 agent REPL：配置解析出模型（s03），`@`-提及和 `/`-命令丰富 prompt（s04/s07）、
其中 `@codebase` 由索引支撑（s05），回复经提供方流式产出（s01/s02），`tool_use` 块
派发给本地内置工具（s06）或把 `mcp://` 工具路由经本章的客户端（s10），编辑则作为
流式 diff 应用（s09）。
