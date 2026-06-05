---
title: "附录B · 上游对照表"
slug: appendix-b-upstream-map
kind: appendix
est_read_min: 7
---

# 附录B · 上游对照表

> 给想把我们的 Go mini 和真东西对照着读的读者。每一行都指向 `continuedev/continue` 中钉在 SHA `cb273098d968906d25ee737b454f0b5f13ea2482` 上的一个文件，说明它干什么，并把它系到那个重新实现它的章节（`s0X`）上。把它当查找表用，而不是叙述——把上游文件和我们的 `agents/s0X-*` 模块并排打开，横向对读。

---

## 阅读顺序

如果你想按课程攀升的方式读上游，照这条路径走。每一步都是该章所需的*最小*上游表面；下面的文件-章节表是详尽版。

1. `core/llm/streamChat.ts`——入口生成器 `llmStreamChat`（`s01`）。整台引擎从一个 `async function*` 起步。
2. `core/llm/index.ts`——`BaseLLM` 及其 `streamChat`（`s01`/`s02`）。每个模型类都继承的多态提供方基类。
3. `core/llm/llms/Anthropic.ts`——`_streamChat` + `handleResponse`（`s02`）。一个把线格式翻译成 chunk 的具体提供方。
4. `core/config/load.ts`——`selectedModelByRole` / `modelsByRole`（`s03`）。配置如何按角色挑模型。
5. `core/context/providers/index.ts`——`Providers` 注册表（`s04`）。插件数组（见附录A）。
6. `core/context/retrieval/retrieval.ts`——`retrieveContextItemsFromEmbeddings`（`s05`）。`@codebase` 背后的嵌入并排序。
7. `core/tools/callTool.ts`——`callTool` / `callBuiltInTool`（`s06`）。智能体式的工具分发那一步。
8. `core/diff/streamDiff.ts`——`streamDiff`（`s09`）。流式逐行 diff，编辑的回报。
9. `core/context/mcp/MCPManagerSingleton.ts`——连接池（`s10`）。最进阶的集成，压轴。

## 文件-章节映射

所有路径相对仓库根，处于 SHA `cb273098d968906d25ee737b454f0b5f13ea2482`。"行号"指向下一列里点名的那个符号。

| 上游文件 | 行号 | 它做什么 | 我们的章节 |
| --- | --- | --- | --- |
| `core/llm/streamChat.ts` | L11-160 | `llmStreamChat`——驱动一次聊天回合并产出 chunk 的顶层生成器 | s01 |
| `core/llm/index.ts` | L1118 | `BaseLLM.streamChat`——所有提供方共享的公开流式入口 | s01 |
| `core/llm/index.ts` | L91-210 | `BaseLLM`——抽象多态提供方基类（替换点） | s02 |
| `core/llm/index.ts` | L1436 | `BaseLLM._streamChat`——子类覆写的每提供方受保护钩子 | s02 |
| `core/llm/llms/Anthropic.ts` | L403 | `Anthropic._streamChat`——POST `/v1/messages` 并流式读响应 | s02 |
| `core/llm/llms/Anthropic.ts` | L265-401 | `Anthropic.handleResponse`——把 Anthropic SSE 事件解析成 chunk | s02 |
| `core/llm/llms/OpenAI.ts` | L1 | `OpenAI` 提供方——证明抽象成立的第二种线格式 | s02 |
| `core/config/ConfigHandler.ts` | L42 | `ConfigHandler` 类——掌管配置生命周期与重载 | s03 |
| `core/config/ConfigHandler.ts` | L607 | `ConfigHandler.loadConfig`——解析出活动的 `ContinueConfig` | s03 |
| `core/config/load.ts` | L519 | `selectedModelByRole`——每个角色选定的那一个模型 | s03 |
| `core/config/load.ts` | L41 | `llmFromDescription` 导入——提供方名 → 构造器的工厂 | s03 |
| `core/context/index.ts` | L10-38 | `BaseContextProvider`——每个 `@`-提供方继承的抽象基类 | s04 |
| `core/context/providers/index.ts` | L43-75 | `Providers` 注册表数组——插件集合（附录A） | s04 |
| `core/context/providers/index.ts` | L77-83 | `contextProviderClassFromName`——按 `description.title` 查找 | s04 |
| `core/context/providers/FileContextProvider.ts` | L19-78 | `FileContextProvider`——`@file`，读一个路径、给它加围栏 | s04 |
| `core/indexing/CodebaseIndexer.ts` | L48-110 | `CodebaseIndexer`——遍历 + 切块 + 嵌入 + 存储流水线 | s05 |
| `core/indexing/chunk/basic.ts` | L4-47 | `basicChunker`——按行边界切块（tree-sitter 的兜底） | s05 |
| `core/context/retrieval/retrieval.ts` | L11-130 | `retrieveContextItemsFromEmbeddings`——嵌入查询、排序、返回条目 | s05 |
| `core/tools/callTool.ts` | L235-280 | `callTool`——把一个 `tool_use` 分发给内置工具或 URI | s06 |
| `core/tools/callTool.ts` | L187-230 | `callBuiltInTool`——运行一个具名的本地工具 | s06 |
| `core/commands/slash/customSlashCommand.ts` | L3-16 | `convertCustomCommandToSlashCommand`——YAML 命令 → `SlashCommand` | s07 |
| `core/llm/streamChat.ts` | L54-115 | `llmStreamChat` 内的旧式斜杠命令分发分支 | s07 |
| `core/autocomplete/CompletionProvider.ts` | L33-120 | `CompletionProvider`——构建 FIM 提示词、过滤行流 | s08 |
| `core/llm/index.ts` | L607-660 | `BaseLLM.streamFim`——中间填充流式入口 | s08 |
| `core/diff/streamDiff.ts` | L14-83 | `streamDiff`——惰性按行匹配的 `same`/`old`/`new` diff 流 | s09 |
| `core/edit/streamDiffLines.ts` | L77-199 | `streamDiffLines`——围绕 `streamDiff` 的编辑提示词封装 | s09 |
| `core/diff/myers.ts` | L29-58 | `myersDiff`——紧凑的全文 diff 兜底 | s09 |
| `core/context/mcp/MCPManagerSingleton.ts` | L6-75 | `MCPManagerSingleton`——按服务器 id 作键的连接池 | s10 |
| `core/tools/callTool.ts` | L52-65 | `encodeMCPToolUri` / `decodeMCPToolUri`——`mcp://id/tool` 编解码 | s10 |
| `core/tools/callTool.ts` | L67-185 | `callToolFromUri`——把带 URI 的工具路由到它的连接 | s10 |

## 符号对照表

把我们 Go mini 里的一个名字映射到它的上游对应物。`File:line` 钉在上述 SHA 上。

| 我们的类型 / 函数 | 上游对应物 | File:line |
| --- | --- | --- |
| `LLM` 接口 | `BaseLLM`（抽象类） | `core/llm/index.ts:91` |
| `StreamChat` 方法 | `BaseLLM.streamChat` | `core/llm/index.ts:1118` |
| `StreamChunk` 结构体 | `Anthropic.handleResponse` 的 yield | `core/llm/llms/Anthropic.ts:265` |
| `Message` / `ContentBlock` | `convertMessageContentToBlocks` | `core/llm/llms/Anthropic.ts:88` |
| `ConfigModel`（按角色） | `selectedModelByRole` | `core/config/load.ts:519` |
| 提供方工厂（`providerName→ctor`） | `llmFromDescription` | `core/config/load.ts:41` |
| `ContextProvider` 接口 | `IContextProvider` | `core/index.d.ts:261` |
| `ContextItem` 结构体 | `ContextItem` 接口 | `core/index.d.ts:459` |
| `Registry` + `Resolve` | `Providers` + `contextProviderClassFromName` | `core/context/providers/index.ts:77` |
| `Tool` 接口 | `Tool` 接口 | `core/index.d.ts:1134` |
| 工具分发 | `callTool` / `callBuiltInTool` | `core/tools/callTool.ts:235` |
| `SlashCommand` 结构体 | `SlashCommandDescription` | `core/index.d.ts:957` |
| `IndexEntry` 结构体 | `Chunk` 接口 | `core/index.d.ts:45` |
| `basicChunker` | `basicChunker` | `core/indexing/chunk/basic.ts:4` |
| `DiffLine` + `streamDiff` | `DiffLine` + `streamDiff` | `core/diff/streamDiff.ts:14` |
| MCP uri 编解码 | `encodeMCPToolUri` | `core/tools/callTool.ts:52` |

## 建议练手

1. **对照注册表。** 把 `core/context/providers/index.ts:43` 和 `agents/s04-context-providers/context.go` 并排打开。上游的查找是线性的 `.find(... title === name)`；我们的是 `map`。往上游数组里加一个标题重复的提供方、再往我们的 `Register` 里加一个——观察只有 Go 版本会报告冲突。写一句话谈这个权衡。
2. **追踪一个 chunk。** 从 `core/llm/streamChat.ts:11` 出发，跟一个文本增量穿过 `BaseLLM.streamChat`（`core/llm/index.ts:1118`）进入 `Anthropic.handleResponse`（`core/llm/llms/Anthropic.ts:265`）。然后找到我们 `s01` 的 `main.go` 里做等价 SSE 解析的地方。记下一处上游做了而 mini 省略了的事。
3. **移植一个提供方。** 挑一个 `s04` 没覆盖的简单上游提供方——`ClipboardContextProvider.ts` 或 `OSContextProvider.ts` 都不错——往 `agents/s04-context-providers/providers.go` 里加一个 Go 等价物。它只需要 `Name/Title/Description/GetContextItems` 和一次 `Register` 调用。
4. **找出 FIM 接缝。** 把 `BaseLLM.streamFim`（`core/llm/index.ts:607`）和 `s08` 的提示词构建器对比。指出 `CompletionProvider`（`core/autocomplete/CompletionProvider.ts:33`）施加、而我们 mini 复现的那两个停止条件过滤器。
5. **往返一个 MCP uri。** 读 `encodeMCPToolUri`/`decodeMCPToolUri`（`core/tools/callTool.ts:52-65`），然后针对 `agents/s10-mcp-integration` 的编解码写一个 Go 测试，断言 `decode(encode(id, tool)) == (id, tool)`。

## 注意事项

- **行号钉在 SHA `cb273098d968906d25ee737b454f0b5f13ea2482` 上。** `continue` 迭代很快；在 `main` 上这些文件会漂移。在相信任何行号之前，务必先 `git checkout cb273098`（或在该提交处浏览仓库）。`.learn/upstream/` 下的本地副本已经处于这个 SHA。
- **区间是点名一个符号，而非精确跨度。** "L11-160" 的意思是"`llmStreamChat` 生成器从第 11 行开始、相关函数体跑到大约 160"；把第二个数字当近似值。单行引用（例如 `:1118`）指向声明处。
- **mini 是有意偏离的。** 每个 `s0X` 都孤立地重新实现*一个*机制，并且是自己的 Go 模块、没有跨章节导入，所以共享类型按章重声明。流被建模为 `<-chan StreamChunk`（Go 没有 `AsyncGenerator`）；嵌入用确定性哈希伪嵌入器，而非 LanceDB；`s05` 只按行切块（没有 tree-sitter）；`s10` 只说 `tools/list` + `tools/call`。这张表告诉你上游*在哪里*看，而不是说代码逐行吻合。
- **本表里没有总集篇。** 计划里描述了一个 `s_full` 集成体，但这张表覆盖 `s01`-`s10`——那些和上游机制一一对应的章节。总集篇只是把它们重新接线，所以它的上游"源头"就是上面这些行的并集。
- **`core/index.d.ts` 是类型目录，不是逻辑。** 指向那里的行（`ContextItem`、`Tool`、`Chunk`、`SlashCommandDescription`、`IContextProvider`）点名的是接口*声明*；行为活在文件-章节表里列出的那些实现文件中。
