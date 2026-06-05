# learn-continue

> 用 Go 渐进式重新实现 [Continue](https://github.com/continuedev/continue) 的核心引擎 —— 每一章配一段上游 TypeScript 源码精读。

[English](./README.en.md) ｜ 简体中文

## 这是什么

[Continue](https://github.com/continuedev/continue) 是一个开源的 AI 代码助手（Apache-2.0），它的 chat、edit、autocomplete、agent 能力都来自一个被 VS Code 和 JetBrains 共享的 TypeScript 核心引擎 `core/`。

**learn-continue** 不教你怎么「用」这个插件，而是带你把 `core/` 这套引擎一层层重新造出来。课程从最小的聊天循环起步，每一章只孤立上游 `core/` 里的**一个机制**，用一份可运行的精简 Go 代码重新实现它，并在章末对照上游的 TypeScript 源码。

设计原则：

- **渐进式**：从 s01 的最小聊天循环，爬升到最进阶的 MCP 集成。
- **自包含**：每一章都是一个独立的 Go module（`learn-continue/sNN`），不跨章 import —— 每章按需重新声明它要用的那一小块共享类型。
- **对照上游**：每章末尾的「上游源码阅读」把 mini 版和真实的 `core/` 源码连起来，你能顺着指针读到生产代码。

## 课程

| # | 章节 | 机制（对应 `core/...`） | 状态 |
| --- | --- | --- | --- |
| s01 | [最小聊天循环](./docs/zh/s01-minimum-chat-loop.md) | `core/llm/streamChat.ts` + `core/llm/index.ts` `streamChat` | ✅ |
| s02 | [提供方抽象](./docs/zh/s02-provider-abstraction.md) | `core/llm/index.ts` `BaseLLM` + `core/llm/llms/Anthropic.ts` | ✅ |
| s03 | [配置系统与按角色选模型](./docs/zh/s03-config-system.md) | `core/config/ConfigHandler.ts` + `core/config/load.ts` | ✅ |
| s04 | [上下文提供方（@-提及插件）](./docs/zh/s04-context-providers.md) | `core/context/index.ts` + `core/context/providers/index.ts` | ✅ |
| s05 | [代码库索引与检索](./docs/zh/s05-codebase-indexing-retrieval.md) | `core/indexing/CodebaseIndexer.ts` + `core/context/retrieval/retrieval.ts` | ✅ |
| s06 | [工具调用与执行](./docs/zh/s06-tool-calling.md) | `core/tools/callTool.ts` | ✅ |
| s07 | [斜杠命令与提示词组装](./docs/zh/s07-slash-commands.md) | `core/commands/slash/customSlashCommand.ts` | ✅ |
| s08 | [自动补全（中间填充）](./docs/zh/s08-autocomplete-fim.md) | `core/autocomplete/CompletionProvider.ts` + `core/llm/index.ts` `streamFim` | ✅ |
| s09 | [流式 diff 与编辑应用](./docs/zh/s09-streaming-diff-edit.md) | `core/diff/streamDiff.ts` + `core/edit/streamDiffLines.ts` | ✅ |
| s10 | [MCP 集成与工具路由](./docs/zh/s10-mcp-integration.md) | `core/context/mcp/MCPManagerSingleton.ts` + `core/tools/callTool.ts` | ✅ |
| s_full | 全流程集成体 | 把 s01–s10 接成一个 agent REPL | ✅ |
| A | 附录A：上下文提供方插件系统 | `core/context/providers/index.ts` 注册表模式 | ✅ |
| B | 附录B：上游对照表 | 机制 → `core/...` → `sNN` 对照表 | ✅ |

## 快速开始

每一章是一个独立的 Go module。跑第一章：

```bash
cd agents/s01-minimum-chat-loop
export ANTHROPIC_API_KEY=sk-ant-...        # 真实调用需要
go run . "explain this codebase"
```

s01 直接走 Anthropic 的 `/v1/messages` 接口。从 s02 起可以用 `-provider` 标志切换提供方（Anthropic / OpenAI / 离线 fake），离线测试无需联网：

```bash
go test ./...
```

## Web 文档阅读器

仓库自带一个 Next.js 文档阅读器（双语、含上游源码对照视图）：

```bash
cd web
npm install
npm run dev          # 打开 http://localhost:3000
```

## 致谢

- 上游项目 [continuedev/continue](https://github.com/continuedev/continue)（Apache-2.0），本仓库的全部机制与源码引用均来自它。
- 教学形式受 [shareAI-lab/learn-claude-code](https://github.com/shareAI-lab/learn-claude-code) 启发。

## 许可证

[MIT](./LICENSE) © 2026 Ding-Ye

## 多模型支持

所有调用 LLM 的章节（s01、s02）都通过 Provider 抽象支持多家后端：Anthropic 原生 + 任意 OpenAI 兼容端点（DeepSeek / Qwen / Moonshot / Groq / OpenRouter / 本地 vLLM）。详见 [多模型接入指南](docs/zh/multi-model.md)。
