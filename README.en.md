# learn-continue

> A progressive Go re-implementation of [Continue](https://github.com/continuedev/continue)'s core engine — each chapter paired with a reading of the upstream TypeScript source.

English ｜ [简体中文](./README.md)

## What this is

[Continue](https://github.com/continuedev/continue) is an open-source AI code assistant (Apache-2.0). Its chat, edit, autocomplete, and agent features all come from a single TypeScript core engine, `core/`, shared by the VS Code and JetBrains extensions.

**learn-continue** doesn't teach you how to *use* the extension — it walks you through rebuilding that `core/` engine one layer at a time. The course starts from a minimum chat loop and, chapter by chapter, isolates **one mechanism** from the upstream `core/` tree, re-implements a tiny runnable Go version of it, and ends each chapter by reading the corresponding upstream TypeScript source.

Design principles:

- **Progressive**: from s01's minimum chat loop up to the most advanced topic, MCP integration.
- **Self-contained**: every chapter is a standalone Go module (`learn-continue/sNN`) with no cross-chapter imports — each redeclares the small slice of shared types it needs.
- **Paired with upstream**: the "Upstream Source Reading" section at the end of every chapter links the mini version to the real `core/` source, so you can follow the pointers straight into production code.

## Curriculum

| # | Chapter | Mechanism (`core/...`) | Status |
| --- | --- | --- | --- |
| s01 | [Minimum chat loop](./docs/en/s01-minimum-chat-loop.md) | `core/llm/streamChat.ts` + `core/llm/index.ts` `streamChat` | ✅ |
| s02 | [Provider abstraction](./docs/en/s02-provider-abstraction.md) | `core/llm/index.ts` `BaseLLM` + `core/llm/llms/Anthropic.ts` | ✅ |
| s03 | [Config system & models-by-role](./docs/en/s03-config-system.md) | `core/config/ConfigHandler.ts` + `core/config/load.ts` | ✅ |
| s04 | [Context providers (@-mention plugins)](./docs/en/s04-context-providers.md) | `core/context/index.ts` + `core/context/providers/index.ts` | ✅ |
| s05 | [Codebase indexing & retrieval](./docs/en/s05-codebase-indexing-retrieval.md) | `core/indexing/CodebaseIndexer.ts` + `core/context/retrieval/retrieval.ts` | ✅ |
| s06 | [Tool calling & execution](./docs/en/s06-tool-calling.md) | `core/tools/callTool.ts` | ✅ |
| s07 | [Slash commands & prompt composition](./docs/en/s07-slash-commands.md) | `core/commands/slash/customSlashCommand.ts` | ✅ |
| s08 | [Autocomplete (fill-in-the-middle)](./docs/en/s08-autocomplete-fim.md) | `core/autocomplete/CompletionProvider.ts` + `core/llm/index.ts` `streamFim` | ✅ |
| s09 | [Streaming diff & edit apply](./docs/en/s09-streaming-diff-edit.md) | `core/diff/streamDiff.ts` + `core/edit/streamDiffLines.ts` | ✅ |
| s10 | [MCP integration & tool routing](./docs/en/s10-mcp-integration.md) | `core/context/mcp/MCPManagerSingleton.ts` + `core/tools/callTool.ts` | ✅ |
| s_full | Full integration | wires s01–s10 into one agent REPL | ✅ |
| A | Appendix A: context providers as a plugin system | `core/context/providers/index.ts` registry pattern | ✅ |
| B | Appendix B: upstream map | mechanism → `core/...` → `sNN` table | ✅ |

## Quickstart

Each chapter is a standalone Go module. Run the first one:

```bash
cd agents/s01-minimum-chat-loop
export ANTHROPIC_API_KEY=sk-ant-...        # required for real calls
go run . "explain this codebase"
```

s01 talks to Anthropic's `/v1/messages` endpoint directly. From s02 onward you can switch backends with a `-provider` flag (Anthropic / OpenAI / an offline fake), and the tests run without a network:

```bash
go test ./...
```

## Web doc viewer

The repo ships a Next.js doc viewer (bilingual, with an upstream source-reading view):

```bash
cd web
npm install
npm run dev          # open http://localhost:3000
```

## Acknowledgements

- Upstream project [continuedev/continue](https://github.com/continuedev/continue) (Apache-2.0) — every mechanism and source reference in this repo comes from it.
- Pedagogy inspired by [shareAI-lab/learn-claude-code](https://github.com/shareAI-lab/learn-claude-code).

## License

[MIT](./LICENSE) © 2026 Ding-Ye

## Multi-model support

Every chapter that calls an LLM (s01, s02) supports multiple backends through the Provider abstraction: native Anthropic plus any OpenAI-compatible endpoint (DeepSeek / Qwen / Moonshot / Groq / OpenRouter / local vLLM). See the [multi-model guide](docs/en/multi-model.md).
