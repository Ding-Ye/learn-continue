# s_full · 全流程集成体

> capstone：把 s01–s10 的十个独立机制拼装成**一个可运行的命令行 agent**。
> 本章是**导读型文档**，不引入新源码——它解释这些子系统如何彼此咬合，
> 以及每个步骤落在哪一章的哪个真实函数上。读它之前，建议先读完 s01–s10。

---

## 架构总览

整条管线从配置出发，逐层把"用户输入"加工成"流式回复 + 可执行动作"。
`config.yaml` 决定用哪个 Provider；Provider 喂给聊天循环；输入在进入循环前先被
上下文提供方与索引检索富集；模型吐出的 `tool_use` 再分流到本地工具或远程 MCP；
若回复是一次编辑，则走流式 diff 应用。一句话：**配置定路由，上下文定输入，
工具与 MCP 定动作，diff 定落盘。**

```
                          ┌──────────────┐
   config.yaml ─────────► │ Config (s03) │  按角色选模型
                          └──────┬───────┘
                                 │ BuildLLM
                                 ▼
   用户输入 ──► [@提及 / 斜杠解析] ──► ┌────────────────┐
        │                            │ Provider (s02) │◄─ s01 聊天循环
        ├─ @file/@dir (s04) ─┐       └───────┬────────┘
        ├─ @codebase (s05) ──┤ 富集          │ StreamChunk 流
        └─ /edit /commit(s07)┘ prompt        ▼
                                      ┌────────────────┐
                                      │  agent 循环    │
                                      └───┬────────┬───┘
                              tool_use    │        │  edit 输出
                            ┌─────────────┘        └──────────┐
                            ▼                                  ▼
                   ┌──────────────┐  mcp:// 路由       ┌───────────────┐
                   │ Tools (s06)  │◄──► MCP (s10)      │ 流式diff (s09) │
                   └──────────────┘                   └───────────────┘
   旁路子命令：自动补全 FIM (s08) —— 复用同一 Provider 层，独立 --fim 入口
```

---

## 执行轨迹

下面是一次 agent 聊天请求从输入到落盘的 14 步，每一步都标注它对应到哪一章的真实函数
（文件均已在仓库中验证存在）：

1. **加载配置。** 启动时读 `config.yaml`，解析出 `models:` 列表 ——
   `agents/s03-config-system/config.go` 的 `LoadConfig`。
2. **按角色选模型。** 取 `chat` 角色的首选条目 ——
   `agents/s03-config-system/config.go` 的 `SelectModel`。
3. **实例化 Provider。** 用 `providerName → 构造器` 工厂建出具体 `LLM` ——
   `agents/s03-config-system/config.go` 的 `BuildLLM`（内部对应 s02
   `agents/s02-provider-abstraction/registry.go` 的 `constructLLM`）。
4. **读取用户输入行。** REPL 收到一行原始文本，准备解析其中的 `@` 与 `/`。
5. **解析 @-提及。** 抽出 `@name query` 片段与剩余正文 ——
   `agents/s04-context-providers/context.go` 的 `ParseMentions`。
6. **解析斜杠命令。** 若以 `/name` 打头，识别命令名与参数 ——
   `agents/s07-slash-commands/slash.go` 的 `ParseSlash`。
7. **富集上下文。** 对每个提及调用其提供方，收集 `ContextItem` ——
   `agents/s04-context-providers/context.go` 的 `Enrich`。
8. **`@codebase` 走索引检索。** 嵌入 query、余弦排序取 top-N ——
   `agents/s05-codebase-indexing-retrieval/index.go` 的 `Search`
   （索引由 `IndexDir` 预先构建）。
9. **组装 prompt。** 把上下文片段拼到用户正文前，形成消息序列 ——
   `agents/s04-context-providers/context.go` 的 `BuildPrompt`。
10. **斜杠命令分流（如有）。** `/edit`、`/commit` 等走模板组装后再交聊天循环 ——
    `agents/s07-slash-commands/slash.go` 的 `Dispatch`。
11. **流式调用模型。** 经选定 Provider 发起 SSE 请求，逐块产出 ——
    `agents/s02-provider-abstraction/provider.go` 的 `StreamChat`
    （SSE 解析见 s01 `agents/s01-minimum-chat-loop/provider.go` 的 `decodeAnthropicSSE`，
    顶层循环见 `agents/s01-minimum-chat-loop/chat.go` 的 `Chat`）。
12. **检测 `tool_use`，安全解析参数。** 模型请求调用工具时，先稳健解析 JSON 参数 ——
    `agents/s06-tool-calling/calltool.go` 的 `safeParseArgs`，随后 `callTool` 执行。
13. **本地工具 vs MCP 路由。** 若工具名形如 `mcp://<id>/<tool>`，路由到远程服务器 ——
    `agents/s10-mcp-integration/mcp.go` 的 `CallTool`（工具表由 `MergeMCPTools` 预先合并）；
    否则走 s06 本地内建。结果包成 `tool_result` 回填 ——
    `agents/s06-tool-calling/calltool.go` 的 `ToolResultBlock`，再回到第 11 步继续循环。
13b. **（自动补全旁路）。** `--fim` 子命令不走聊天，而是从光标前后取 prefix/suffix ——
    `agents/s08-autocomplete-fim/autocomplete.go` 的 `extractPrefixSuffix`，
    经 `Complete` 产出中间填充。
14. **应用编辑。** 若回复是一次代码重写，逐行匹配并增量产出 diff，最终物化新文件 ——
    `agents/s09-streaming-diff-edit/diff.go` 的 `streamDiffLines` 与 `apply`。

---

## 跨章交互图

下图把上面的轨迹画成时序，并标注哪些是**稳定契约**（编译期固定的接口），
哪些是**动态分发**（运行期按数据选择实现）：

```
REPL        Config      Registry      Provider     Agent循环     Tools/MCP    Diff
 │   read     │            │             │            │            │           │
 │──input────►│            │             │            │            │           │
 │  SelectModel/BuildLLM   │             │            │            │           │
 │◄───LLM─────┤            │             │            │            │           │
 │  ParseMentions+Enrich   │             │            │            │           │
 │──────query─┼───────────►│ (按 name 动态分发提供方) │            │           │
 │◄──ContextItem[]─────────┤             │            │            │           │
 │  BuildPrompt → messages │             │            │            │           │
 │────────────messages────────────────► │            │            │           │
 │            │            │  StreamChat │  «稳定契约: LLM 接口»   │           │
 │◄═══════════════ StreamChunk 流 ═══════┤            │            │           │
 │            │            │             │  tool_use? │            │           │
 │            │            │             │            │──dispatch─►│           │
 │            │            │             │  «动态分发: 本地 vs mcp://»          │
 │            │            │             │            │◄─result────┤           │
 │            │            │             │            │  tool_result 回填→循环  │
 │            │            │             │            │  edit 输出 │           │
 │            │            │             │            │────────────┼──apply───►│
 │◄════════════════════════ 最终文本 / 落盘 ═════════════════════════════════ │
```

- **稳定契约**：`LLM`、`Tool`、`ContextProvider` 三个接口跨章不变——
  聊天循环只依赖 `LLM.StreamChat`，agent 只依赖 `Tool.Call`，富集只依赖
  `ContextProvider.GetContextItems`。换实现不改调用方，这是整套组合得以成立的基石。
- **动态分发**：提供方按 `@name` 选、工具按名字（含 `mcp://` 前缀）选、模型按角色选——
  三处都用注册表 map 在运行期查表，对应上游的 `Providers` 数组与 `MCPManagerSingleton`。

---

## 故意省略

集成体追求"看清装配关系"，因此沿用各章的教学化替身，刻意不引入生产级重器：

| 省略项 | 真实 Continue 的做法 | 本章为何省略 |
| --- | --- | --- |
| 真实嵌入模型 + LanceDB | 调用嵌入 API，向量存入 LanceDB | s05 用确定性哈希伪嵌入 + 内存余弦，免网络、可离线测试 |
| tree-sitter 语法切块 | 按 AST 边界切 chunk | s05 用上游自带的行级 `basicChunker` 兜底，纯 Go 可构建 |
| IDE 协议（IPC/协议层） | 经 messenger 与编辑器双向通信 | 本章是 CLI REPL，输入输出走 stdin/stdout |
| GUI / 编辑器面板 | React 前端 + webview | 与"理解 core 组合"无关，纯展示层 |
| NextEdit（下一处编辑预测） | 预测并提示下一处改动 | 超出 agent 主循环范围，独立子系统 |
| reranking 重排 | 用 reranker 模型对召回结果二次排序 | s05 已展示召回—排序骨架，重排只是可插拔的一环 |
| 遥测 / 埋点 | 上报使用与延迟指标 | 与教学主线无关，且涉及隐私与网络 |
| 文档抓取（@docs 爬取） | 抓取并索引外部文档站 | 与 @codebase 索引机理重复，省略以保持聚焦 |
| 完整 MCP 协议 | 全量 MCP SDK（资源、提示、采样…） | s10 只实现 `tools/list`+`tools/call`，够讲路由 |
| 多模型并发 / 流控 | 请求队列、限流、重试 | 偏运维，与组合关系无关 |

---

## 延伸阅读

- **逐章回看**：`docs/zh/s01-...` 到 `docs/zh/s10-...`——本章每一步都指回它们；
  对照轨迹第 1–14 步重读，能把"单点机制"串成"整机视图"。
- **附录 A：上下文提供方插件系统**（`docs/zh/appendix-a-context-providers-plugin-system.md`）——
  深入 s04 的注册表与 `extras` 依赖注入，理解轨迹第 5–9 步为何能"开闭可扩展"。
- **附录 B：上游对照表**（`docs/zh/appendix-b-upstream-map.md`）——
  每个 Go 函数到 `core/...` 真实符号的映射，便于和 Continue 源码 diff。
- **上游源码**：`continuedev/continue` @ `cb27309` 的 `core/` 树——
  尤其 `core/llm/streamChat.ts`（聊天循环）与 `core/tools/callTool.ts`（工具/MCP 路由），
  是本章组合关系的两处枢纽。
- **运行各章**：每个 `agents/sNN-*/` 都是独立 Go 模块，`go test ./...` 全部离线可过；
  想看"活的"装配，按轨迹顺序逐章跑一遍最直观。
