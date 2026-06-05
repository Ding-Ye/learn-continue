---
title: "Appendix B · Upstream map"
slug: appendix-b-upstream-map
kind: appendix
est_read_min: 7
---

# Appendix B · Upstream map

> A reference for readers who want to diff our Go mini against the real thing. Every row points at a file in `continuedev/continue` pinned to SHA `cb273098d968906d25ee737b454f0b5f13ea2482`, names what it does, and ties it to the chapter (`s0X`) that re-implements it. Use it as a lookup table, not a narrative — open the upstream file beside our `agents/s0X-*` module and read across.

---

## Reading order

If you want to read upstream the way the curriculum climbs, follow this path. Each step is the *minimum* upstream surface for that chapter; the file-to-session table below is the exhaustive version.

1. `core/llm/streamChat.ts` — the entry generator `llmStreamChat` (`s01`). The whole engine starts as one `async function*`.
2. `core/llm/index.ts` — `BaseLLM` and its `streamChat` (`s01`/`s02`). The polymorphic provider base every model class extends.
3. `core/llm/llms/Anthropic.ts` — `_streamChat` + `handleResponse` (`s02`). One concrete provider translating a wire format into chunks.
4. `core/config/load.ts` — `selectedModelByRole` / `modelsByRole` (`s03`). How a config picks a model per role.
5. `core/context/providers/index.ts` — the `Providers` registry (`s04`). The plugin array (see Appendix A).
6. `core/context/retrieval/retrieval.ts` — `retrieveContextItemsFromEmbeddings` (`s05`). Embed-and-rank behind `@codebase`.
7. `core/tools/callTool.ts` — `callTool` / `callBuiltInTool` (`s06`). The agentic tool-dispatch step.
8. `core/diff/streamDiff.ts` — `streamDiff` (`s09`). Streaming line-diff, the edit payoff.
9. `core/context/mcp/MCPManagerSingleton.ts` — the connection pool (`s10`). The most advanced integration, last.

## File-to-session map

All paths are relative to the repo root, at SHA `cb273098d968906d25ee737b454f0b5f13ea2482`. "Lines" point at the symbol named in the next column.

| Upstream file | Lines | What it does | Our session |
| --- | --- | --- | --- |
| `core/llm/streamChat.ts` | L11-160 | `llmStreamChat` — top-level generator that drives one chat turn and yields chunks | s01 |
| `core/llm/index.ts` | L1118 | `BaseLLM.streamChat` — public streaming entry shared by all providers | s01 |
| `core/llm/index.ts` | L91-210 | `BaseLLM` — abstract polymorphic provider base (the swap point) | s02 |
| `core/llm/index.ts` | L1436 | `BaseLLM._streamChat` — protected per-provider hook subclasses override | s02 |
| `core/llm/llms/Anthropic.ts` | L403 | `Anthropic._streamChat` — POSTs `/v1/messages` and streams the response | s02 |
| `core/llm/llms/Anthropic.ts` | L265-401 | `Anthropic.handleResponse` — parses Anthropic SSE events into chunks | s02 |
| `core/llm/llms/OpenAI.ts` | L1 | `OpenAI` provider — the second wire format proving the abstraction | s02 |
| `core/config/ConfigHandler.ts` | L42 | `ConfigHandler` class — owns config lifecycle and reload | s03 |
| `core/config/ConfigHandler.ts` | L607 | `ConfigHandler.loadConfig` — resolves the active `ContinueConfig` | s03 |
| `core/config/load.ts` | L519 | `selectedModelByRole` — the one model chosen per role | s03 |
| `core/config/load.ts` | L41 | `llmFromDescription` import — provider-name → constructor factory | s03 |
| `core/context/index.ts` | L10-38 | `BaseContextProvider` — abstract base every `@`-provider extends | s04 |
| `core/context/providers/index.ts` | L43-75 | `Providers` registry array — the plugin set (Appendix A) | s04 |
| `core/context/providers/index.ts` | L77-83 | `contextProviderClassFromName` — lookup by `description.title` | s04 |
| `core/context/providers/FileContextProvider.ts` | L19-78 | `FileContextProvider` — `@file`, read a path, fence it | s04 |
| `core/indexing/CodebaseIndexer.ts` | L48-110 | `CodebaseIndexer` — walk + chunk + embed + store pipeline | s05 |
| `core/indexing/chunk/basic.ts` | L4-47 | `basicChunker` — line-bounded chunking (the tree-sitter fallback) | s05 |
| `core/context/retrieval/retrieval.ts` | L11-130 | `retrieveContextItemsFromEmbeddings` — embed query, rank, return items | s05 |
| `core/tools/callTool.ts` | L235-280 | `callTool` — dispatch a `tool_use` to a builtin or a URI | s06 |
| `core/tools/callTool.ts` | L187-230 | `callBuiltInTool` — run a named local tool | s06 |
| `core/commands/slash/customSlashCommand.ts` | L3-16 | `convertCustomCommandToSlashCommand` — YAML command → `SlashCommand` | s07 |
| `core/llm/streamChat.ts` | L54-115 | legacy slash-command dispatch branch inside `llmStreamChat` | s07 |
| `core/autocomplete/CompletionProvider.ts` | L33-120 | `CompletionProvider` — builds FIM prompt, filters the line stream | s08 |
| `core/llm/index.ts` | L607-660 | `BaseLLM.streamFim` — fill-in-the-middle streaming entry | s08 |
| `core/diff/streamDiff.ts` | L14-83 | `streamDiff` — lazy line-matched `same`/`old`/`new` diff stream | s09 |
| `core/edit/streamDiffLines.ts` | L77-199 | `streamDiffLines` — edit-prompt wrapper around `streamDiff` | s09 |
| `core/diff/myers.ts` | L29-58 | `myersDiff` — the compact whole-text diff fallback | s09 |
| `core/context/mcp/MCPManagerSingleton.ts` | L6-75 | `MCPManagerSingleton` — connection pool keyed by server id | s10 |
| `core/tools/callTool.ts` | L52-65 | `encodeMCPToolUri` / `decodeMCPToolUri` — `mcp://id/tool` codec | s10 |
| `core/tools/callTool.ts` | L67-185 | `callToolFromUri` — route a URI-bearing tool to its connection | s10 |

## Symbol cross-reference

Maps a name in our Go mini to its upstream counterpart. `File:line` is pinned to the SHA above.

| Our type / func | Upstream equivalent | File:line |
| --- | --- | --- |
| `LLM` interface | `BaseLLM` (abstract class) | `core/llm/index.ts:91` |
| `StreamChat` method | `BaseLLM.streamChat` | `core/llm/index.ts:1118` |
| `StreamChunk` struct | `Anthropic.handleResponse` yields | `core/llm/llms/Anthropic.ts:265` |
| `Message` / `ContentBlock` | `convertMessageContentToBlocks` | `core/llm/llms/Anthropic.ts:88` |
| `ConfigModel` (by role) | `selectedModelByRole` | `core/config/load.ts:519` |
| provider factory (`providerName→ctor`) | `llmFromDescription` | `core/config/load.ts:41` |
| `ContextProvider` interface | `IContextProvider` | `core/index.d.ts:261` |
| `ContextItem` struct | `ContextItem` interface | `core/index.d.ts:459` |
| `Registry` + `Resolve` | `Providers` + `contextProviderClassFromName` | `core/context/providers/index.ts:77` |
| `Tool` interface | `Tool` interface | `core/index.d.ts:1134` |
| tool dispatch | `callTool` / `callBuiltInTool` | `core/tools/callTool.ts:235` |
| `SlashCommand` struct | `SlashCommandDescription` | `core/index.d.ts:957` |
| `IndexEntry` struct | `Chunk` interface | `core/index.d.ts:45` |
| `basicChunker` | `basicChunker` | `core/indexing/chunk/basic.ts:4` |
| `DiffLine` + `streamDiff` | `DiffLine` + `streamDiff` | `core/diff/streamDiff.ts:14` |
| MCP uri codec | `encodeMCPToolUri` | `core/tools/callTool.ts:52` |

## Suggested exercises

1. **Diff the registry.** Open `core/context/providers/index.ts:43` and `agents/s04-context-providers/context.go` side by side. The upstream lookup is a linear `.find(... title === name)`; ours is a `map`. Add a duplicate-title provider to the upstream array and one to our `Register` — observe that only the Go version reports the collision. Write a sentence on the trade-off.
2. **Trace one chunk.** Start at `core/llm/streamChat.ts:11` and follow a single text delta through `BaseLLM.streamChat` (`core/llm/index.ts:1118`) into `Anthropic.handleResponse` (`core/llm/llms/Anthropic.ts:265`). Then find where our `s01` `main.go` does the equivalent SSE parse. Note one thing the upstream does that the mini omits.
3. **Port a provider.** Pick a simple upstream provider not covered by `s04` — `ClipboardContextProvider.ts` or `OSContextProvider.ts` are good — and add a Go equivalent to `agents/s04-context-providers/providers.go`. It needs only `Name/Title/Description/GetContextItems` and a `Register` call.
4. **Find the FIM seam.** Compare `BaseLLM.streamFim` (`core/llm/index.ts:607`) with `s08`'s prompt builder. Identify the two stop-condition filters `CompletionProvider` (`core/autocomplete/CompletionProvider.ts:33`) applies that our mini reproduces.
5. **Round-trip an MCP uri.** Read `encodeMCPToolUri`/`decodeMCPToolUri` (`core/tools/callTool.ts:52-65`), then write a Go test asserting `decode(encode(id, tool)) == (id, tool)` against `agents/s10-mcp-integration`'s codec.

## Caveats

- **Line numbers are pinned to SHA `cb273098d968906d25ee737b454f0b5f13ea2482`.** `continue` moves fast; on `main` these files will have drifted. Always `git checkout cb273098` (or browse the repo at that commit) before trusting a line number. The local copy under `.learn/upstream/` is already at this SHA.
- **Ranges name a symbol, not an exact span.** "L11-160" means "the `llmStreamChat` generator starts at line 11 and the relevant body runs to about 160"; treat the second number as approximate. The single-line refs (e.g. `:1118`) point at the declaration.
- **The mini intentionally diverges.** Each `s0X` re-implements *one* mechanism in isolation and is its own Go module with no cross-session imports, so shared types are redeclared per chapter. Streams are modeled as `<-chan StreamChunk` (Go has no `AsyncGenerator`); embeddings use a deterministic hashing pseudo-embedder, not LanceDB; `s05` chunks by line only (no tree-sitter); `s10` speaks just `tools/list` + `tools/call`. The map tells you *where* to look upstream, not that the code matches line-for-line.
- **No capstone in this table.** The plan describes an `s_full` integration, but this map covers `s01`-`s10` — the chapters with a one-to-one upstream mechanism. The capstone simply re-wires those, so its upstream "source" is the union of the rows above.
- **`core/index.d.ts` is the type catalog, not logic.** Rows pointing there (`ContextItem`, `Tool`, `Chunk`, `SlashCommandDescription`, `IContextProvider`) name interface *declarations*; the behavior lives in the implementation files listed in the file-to-session table.
