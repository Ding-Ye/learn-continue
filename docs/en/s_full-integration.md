# s_full · Full integration

> Capstone: assemble the ten isolated mechanisms from s01–s10 into **one runnable
> command-line agent**. This is a **guide-style document** — it adds no new source
> code. It explains how the subsystems mesh, and which real function in which
> chapter each step lands on. Read s01–s10 first.

---

## Architecture Overview

The pipeline starts at configuration and refines "user input" into "a streamed reply
plus executable actions." `config.yaml` picks the Provider; the Provider feeds the
chat loop; input is enriched by context providers and index retrieval *before* it
enters the loop; the model's `tool_use` blocks fan out to local tools or a remote
MCP server; and if the reply is an edit, it flows through streaming diff apply. In
one line: **config decides routing, context decides input, tools and MCP decide
actions, diff decides what hits disk.**

```
                          ┌──────────────┐
   config.yaml ─────────► │ Config (s03) │  model-by-role
                          └──────┬───────┘
                                 │ BuildLLM
                                 ▼
   user input ──► [@-mention / slash parse] ──► ┌────────────────┐
        │                                       │ Provider (s02) │◄─ s01 chat loop
        ├─ @file/@dir (s04) ─┐                  └───────┬────────┘
        ├─ @codebase (s05) ──┤ enrich                   │ StreamChunk stream
        └─ /edit /commit(s07)┘ prompt                   ▼
                                                ┌────────────────┐
                                                │   agent loop   │
                                                └───┬────────┬───┘
                                        tool_use    │        │  edit output
                                      ┌─────────────┘        └──────────┐
                                      ▼                                  ▼
                             ┌──────────────┐  mcp:// route       ┌───────────────┐
                             │ Tools (s06)  │◄──► MCP (s10)        │ stream diff(s09)│
                             └──────────────┘                     └───────────────┘
   side subcommand: autocomplete FIM (s08) — reuses the same Provider layer, --fim
```

---

## Execution Trace

Below are the 14 steps a single agent chat request takes from input to disk. Each
cites the real function in its chapter (every file is verified to exist in the repo):

1. **Load config.** At startup, read `config.yaml` and parse the `models:` list —
   `agents/s03-config-system/config.go` `LoadConfig`.
2. **Select model by role.** Take the preferred entry for the `chat` role —
   `agents/s03-config-system/config.go` `SelectModel`.
3. **Instantiate the Provider.** Build a concrete `LLM` via the
   `providerName → constructor` factory — `agents/s03-config-system/config.go`
   `BuildLLM` (which calls into s02's
   `agents/s02-provider-abstraction/registry.go` `constructLLM`).
4. **Read the user input line.** The REPL receives one raw line, ready to parse its
   `@` and `/` markers.
5. **Parse @-mentions.** Extract `@name query` fragments and the residual text —
   `agents/s04-context-providers/context.go` `ParseMentions`.
6. **Parse slash commands.** If the line leads with `/name`, resolve the command name
   and argument — `agents/s07-slash-commands/slash.go` `ParseSlash`.
7. **Enrich context.** For each mention, invoke its provider and collect
   `ContextItem`s — `agents/s04-context-providers/context.go` `Enrich`.
8. **`@codebase` runs index retrieval.** Embed the query, cosine-rank, take top-N —
   `agents/s05-codebase-indexing-retrieval/index.go` `Search` (the index is built
   ahead of time by `IndexDir`).
9. **Compose the prompt.** Prepend context snippets to the user text, forming the
   message sequence — `agents/s04-context-providers/context.go` `BuildPrompt`.
10. **Slash dispatch (if any).** `/edit`, `/commit`, etc. compose a templated prompt
    and then hand off to the chat loop — `agents/s07-slash-commands/slash.go`
    `Dispatch`.
11. **Stream the model call.** Fire an SSE request through the selected Provider,
    yielding chunks — `agents/s02-provider-abstraction/provider.go` `StreamChat`
    (SSE parsing in s01's `agents/s01-minimum-chat-loop/provider.go`
    `decodeAnthropicSSE`; the top-level loop is `agents/s01-minimum-chat-loop/chat.go`
    `Chat`).
12. **Detect `tool_use`, safe-parse args.** When the model requests a tool, robustly
    parse the JSON arguments first — `agents/s06-tool-calling/calltool.go`
    `safeParseArgs`, then `callTool` executes.
13. **Local tool vs MCP routing.** If the tool name looks like `mcp://<id>/<tool>`,
    route to the remote server — `agents/s10-mcp-integration/mcp.go` `CallTool` (the
    tool table is pre-merged by `MergeMCPTools`); otherwise run an s06 built-in. Wrap
    the output as a `tool_result` and append it —
    `agents/s06-tool-calling/calltool.go` `ToolResultBlock` — then loop back to step 11.
13b. **(Autocomplete side path.)** The `--fim` subcommand skips chat: it takes
    prefix/suffix around the cursor — `agents/s08-autocomplete-fim/autocomplete.go`
    `extractPrefixSuffix` — and produces a fill-in-the-middle completion via `Complete`.
14. **Apply the edit.** If the reply is a code rewrite, match line-by-line and emit a
    diff incrementally, finally materializing the new file —
    `agents/s09-streaming-diff-edit/diff.go` `streamDiffLines` and `apply`.

---

## Cross-chapter Interaction

The diagram below renders the trace as a sequence, annotating which edges are
**stable contracts** (interfaces fixed at compile time) versus **dynamic dispatch**
(implementation chosen at runtime from data):

```
REPL        Config      Registry      Provider     AgentLoop    Tools/MCP    Diff
 │   read     │            │             │            │            │           │
 │──input────►│            │             │            │            │           │
 │  SelectModel/BuildLLM   │             │            │            │           │
 │◄───LLM─────┤            │             │            │            │           │
 │  ParseMentions+Enrich   │             │            │            │           │
 │──────query─┼───────────►│ (dynamic dispatch by name) │         │           │
 │◄──ContextItem[]─────────┤             │            │            │           │
 │  BuildPrompt → messages │             │            │            │           │
 │────────────messages────────────────► │            │            │           │
 │            │            │  StreamChat │  «stable contract: LLM iface»       │
 │◄═══════════════ StreamChunk stream ═══┤            │            │           │
 │            │            │             │  tool_use? │            │           │
 │            │            │             │            │──dispatch─►│           │
 │            │            │             │  «dynamic dispatch: local vs mcp://»│
 │            │            │             │            │◄─result────┤           │
 │            │            │             │            │  tool_result → loop     │
 │            │            │             │            │  edit out  │           │
 │            │            │             │            │────────────┼──apply───►│
 │◄═══════════════════════ final text / written file ═══════════════════════► │
```

- **Stable contracts**: the three interfaces `LLM`, `Tool`, `ContextProvider` never
  change across chapters — the chat loop depends only on `LLM.StreamChat`, the agent
  only on `Tool.Call`, enrichment only on `ContextProvider.GetContextItems`. Swapping
  an implementation never touches the caller; this is the foundation that makes the
  whole composition possible.
- **Dynamic dispatch**: providers are chosen by `@name`, tools by name (including the
  `mcp://` prefix), models by role — all three look up a registry map at runtime,
  mirroring upstream's `Providers` array and `MCPManagerSingleton`.

---

## Deliberate Omissions

The integration aims to make the *wiring* legible, so it keeps each chapter's teaching
stand-ins and deliberately skips production-grade heavy machinery:

| Omitted | What real Continue does | Why skipped here |
| --- | --- | --- |
| Real embeddings + LanceDB | Calls an embedding API, stores vectors in LanceDB | s05 uses a deterministic hashing pseudo-embedder + in-memory cosine — no network, offline-testable |
| tree-sitter chunking | Chunks code along AST boundaries | s05 uses upstream's own line-based `basicChunker` fallback — buildable in pure Go |
| IDE protocol (IPC layer) | Bidirectional messenger to the editor | This chapter is a CLI REPL; I/O is plain stdin/stdout |
| GUI / editor panel | React frontend + webview | Irrelevant to "understanding core composition" — pure presentation |
| NextEdit (next-edit prediction) | Predicts and suggests the next change | Outside the agent main loop — a separate subsystem |
| reranking | A reranker model re-orders recalled results | s05 already shows the recall→rank skeleton; reranking is just one pluggable stage |
| Telemetry / analytics | Reports usage and latency metrics | Off the teaching path, and touches privacy/network |
| Docs crawling (@docs) | Crawls and indexes external doc sites | Duplicates the @codebase indexing mechanics — omitted to stay focused |
| Full MCP protocol | The complete MCP SDK (resources, prompts, sampling…) | s10 implements only `tools/list`+`tools/call` — enough to teach routing |
| Multi-model concurrency / flow control | Request queues, rate limiting, retries | Ops-flavored, orthogonal to composition |

---

## Read Further

- **Re-read each chapter**: `docs/en/s01-...` through `docs/en/s10-...` — every step
  here points back to them; re-reading against trace steps 1–14 turns "single
  mechanisms" into one "whole-machine view."
- **Appendix A: context providers as a plugin system**
  (`docs/en/appendix-a-context-providers-plugin-system.md`) — a deep dive on s04's
  registry and `extras` dependency injection, explaining why trace steps 5–9 are
  open/closed-extensible.
- **Appendix B: upstream map** (`docs/en/appendix-b-upstream-map.md`) — the mapping
  from each Go function to its real `core/...` symbol, for diffing against Continue.
- **Upstream source**: the `core/` tree of `continuedev/continue` @ `cb27309` —
  especially `core/llm/streamChat.ts` (chat loop) and `core/tools/callTool.ts`
  (tool/MCP routing), the two hubs of this chapter's composition.
- **Run the chapters**: each `agents/sNN-*/` is a standalone Go module; `go test ./...`
  passes fully offline. To see the wiring "live," run them in trace order.
