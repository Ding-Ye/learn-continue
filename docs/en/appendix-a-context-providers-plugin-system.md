---
title: "Appendix A · Context providers as a plugin system"
slug: appendix-a-context-providers-plugin-system
kind: appendix
est_read_min: 9
---

# Appendix A · Context providers as a plugin system

> A narrative deep-dive on the idea behind `s04`: every `@`-mention source in Continue is one implementer of a single interface, discovered through one central registry, and invoked lazily only when the user summons it. This is Continue's extensibility seam — the place where 40+ knowledge sources plug in without anyone editing a dispatcher.

---

## What this appendix is about

`s04` showed you the *code*: a `ContextProvider` interface, a `map`-based registry, an `@`-mention parser. This appendix is about the *idea* that code is an instance of — the **plugin pattern**, and specifically why Continue models "context" as a plugin system rather than a feature list.

When you type `@file src/main.go` or `@codebase "auth flow"` into Continue, you are not calling a built-in command. You are naming a *plugin* and handing it a query. The plugin reads from wherever it knows how to read — disk, a vector index, a GitHub API, your clipboard, a remote MCP server — and hands back a uniform unit of "context" that gets prepended to the prompt. The chat loop never learns what a `@codebase` is; it only learns that *some provider* returned some `ContextItem`s.

That single indirection is what lets Continue ship dozens of context sources and accept community ones, all without the chat path ever growing a `switch`. The goal of this appendix is to make that pattern explicit: name the contract, trace it through the real upstream files, contrast it with our Go mini, and point you at where to read more. By the end you should be able to look at any new `@`-source — one that does not exist yet — and know exactly which three things it must provide and where it would register.

## The mental model

Picture the prompt as a pipeline with a pluggable front stage:

```
   user line:  "explain @file auth.go and @codebase login"
                         │
                         ▼
              ┌──────────────────────┐
              │   @-mention parser    │  pulls (name, query) pairs
              └──────────┬───────────┘
                         │  @file→auth.go   @codebase→login
                         ▼
              ┌──────────────────────┐        ┌──────────────────────────┐
              │   Providers registry  │──look→ │  IContextProvider impls  │
              │  (title → provider)   │  up    │  file · codebase · web · │
              └──────────┬───────────┘        │  terminal · mcp · …      │
                         │                     └──────────────────────────┘
              getContextItems(query, extras)
                         │  returns []ContextItem
                         ▼
              ┌──────────────────────┐
              │  prepend to prompt    │ → model.streamChat(...)
              └──────────────────────┘
```

The contract is small enough to hold in your head. Upstream calls it `IContextProvider` (`core/index.d.ts`). It is two ideas welded together:

1. **A `description`** — static metadata: `title` (the `@`-handle the user types, e.g. `"file"`), `displayTitle` (the menu label, `"Files"`), a one-line `description`, a `type` (`"normal"` | `"submenu"` | …), and an optional `dependsOnIndexing` list. The `title` is the *primary key*: the registry finds a provider by matching it.
2. **A behavior** — `getContextItems(query, extras)` returns `Promise<ContextItem[]>`. This is the only method that does work. Everything a provider produces flows through it.

The crucial design move is **dependency injection via `extras`**. A provider does not hold references to the IDE, the LLM, the embeddings model, or the reranker. Those arrive *at call time* in the `extras` bundle (`ide`, `llm`, `embeddingsProvider`, `reranker`, `fetch`, …). So providers are effectively stateless functions of `(query, extras) → items`. That is what makes them cheap to register (no wiring), trivial to test (pass a fake `extras`), and safe to invoke lazily (nothing runs until a mention names them). A provider that needs a built index declares it up front via `dependsOnIndexing` — `@codebase` declares `["embeddings", "fullTextSearch", "chunk"]` — so the host can refuse or warn before calling rather than failing mid-retrieval.

The win over a hard-coded `switch` is the open/closed principle in its purest form: the dispatch path is **closed** for modification (it only knows the interface) and the provider set is **open** for extension (add an implementer, register it). Adding the 41st provider is a new file plus one array entry — never an edit to the code that *runs* providers.

## How it shows up in upstream

Pinned to SHA `cb273098d968906d25ee737b454f0b5f13ea2482`, the pattern lives in just a few small files under `core/`:

- **The contract** — `core/index.d.ts:261` declares `interface IContextProvider`: a `get description()` getter, `getContextItems(query, extras)` at `:264`, `loadSubmenuItems(args)` at `:269`, and a `deprecationMessage` getter at `:271`. This is the whole plugin surface, in eleven lines.
- **The description shape** — `core/index.d.ts:188` defines `ContextProviderDescription` with `title`, `displayTitle`, `description`, optional `renderInlineAs`, `type`, and optional `dependsOnIndexing`. The `title` field is typed `ContextProviderName`, signalling it is the lookup key.
- **The injected dependencies** — `core/index.d.ts:199` defines `ContextProviderExtras`: `config`, `fullInput`, `embeddingsProvider`, `reranker`, `llm`, `ide`, `selectedCode`, `fetch`, `isInAgentMode`. This is the DI bundle handed to every provider at call time, the reason providers stay stateless.
- **The abstract base** — `core/context/index.ts:10` is `abstract class BaseContextProvider implements IContextProvider`. It stores `options` (`:11`), exposes the subclass's `static description` through an instance getter (`:19-21`), declares `abstract getContextItems` (`:24-27`), and gives `loadSubmenuItems` a default empty implementation (`:29-33`). Every shipped provider extends this.
- **The registry** — `core/context/providers/index.ts:43` is `export const Providers: (typeof BaseContextProvider)[]`, a flat array literal listing every provider class: `FileContextProvider`, `CodebaseContextProvider`, `HttpContextProvider`, `MCPContextProvider`, `TerminalContextProvider`, and ~26 more through `:75`. Registration *is* membership in this array.
- **The lookup** — `core/context/providers/index.ts:77` is `contextProviderClassFromName(name)`, which does `Providers.find((cls) => cls.description.title === name)` (`:80`). A linear scan matching `description.title` — this is the resolution step our Go `map` lookup replaces.
- **A trivial implementer** — `core/context/providers/FileContextProvider.ts:19` extends the base, sets `static description` with `title: "file"` (`:20-25`), and implements `getContextItems` (`:27-51`) by reading the query as a path via `extras.ide.readFile` (`:33`) and returning one fenced `ContextItem` (`:40-50`). Note it never imports an IDE — it uses the one in `extras`.
- **A dependency-declaring implementer** — `core/context/providers/CodebaseContextProvider.ts:9` sets `dependsOnIndexing: ["embeddings", "fullTextSearch", "chunk"]` (`:16`) and implements `getContextItems` (`:19-24`) as a one-liner delegating to `retrieveContextItemsFromEmbeddings(extras, this.options, undefined)` (`:23`). Same interface as `@file`, radically different machinery behind it — the whole point.
- **The extension stories** — the same array at `core/context/providers/index.ts` includes `HttpContextProvider` (`:52`) and `MCPContextProvider` (`:71`). An HTTP endpoint and a remote MCP server join the plugin set exactly the way a local file reader does: implement the interface, add a line. No fork.

Read those nine references in order and you will have seen the entire pattern: a contract, a description, an injected-dependency bundle, an abstract base, a registry array, a name-based lookup, and three providers of escalating complexity all behind the identical signature.

## How our mini reflects it

`agents/s04-context-providers` is the same pattern, shrunk to a runnable Go module with the network and UI sanded off. The mapping is one-to-one:

- **The contract** lives in `agents/s04-context-providers/provider.go` as `interface ContextProvider`. We flatten upstream's `static description` getter into three small methods — `Name()` (upstream's `description.title`), `Title()` (`displayTitle`), `Description()` — and keep the load-bearing `GetContextItems(ctx, query) ([]ContextItem, error)`. The doc comment there spells out the upstream lineage.
- **The DI bundle is deliberately dropped.** Upstream threads `extras` (ide/llm/embeddings/reranker) into every call; our providers are self-contained (they read the filesystem directly), so there is no `extras` parameter. The comment in `provider.go` flags this as the one intentional simplification — the seam where you would re-introduce a bundle if a provider needed the LLM.
- **The registry** is `agents/s04-context-providers/context.go`'s `Registry` — a `map[string]ContextProvider` keyed by `Name()`. `Resolve(name)` is the O(1) analogue of upstream's `Providers.find(... description.title === name)` linear scan; `Register` even *catches* the duplicate-handle collision that upstream's array would silently tolerate.
- **The providers** are in `agents/s04-context-providers/providers.go`: `FileContextProvider` is a faithful port of `FileContextProvider.ts` — query-as-path, read, return one fenced `ContextItem` with basename + short-path labels. `CurrentDirContextProvider` stands in for the `@folder`/`@codebase` family but lists a directory instead of running retrieval, keeping `s04` network-free (the embed-and-rank version is `s05`).
- **The lazy, prepend-ahead-of-chat flow** is `Enrich` in `context.go`: parse `@name query` pairs, resolve each through the registry, call only the named providers, collect their `ContextItem`s, and `BuildPrompt` them as system messages ahead of the user's residual question — the exact shape upstream uses when it gathers items before `model.streamChat`.

Run `go run . -list` in that directory to see the registry enumerate itself, or `go run . "summarize @file provider.go"` to watch a mention resolve into prepended context. The compile-time `var _ ContextProvider = (*FileContextProvider)(nil)` assertions in `providers.go` are the Go way of stating what upstream states by `extends BaseContextProvider`: "this type honors the plugin contract."

## Further reading

- **Upstream, in this order:** `core/index.d.ts:261` (`IContextProvider`) → `core/index.d.ts:188` (`ContextProviderDescription`) → `core/index.d.ts:199` (`ContextProviderExtras`) → `core/context/index.ts:10` (`BaseContextProvider`) → `core/context/providers/index.ts:43` (`Providers` registry) → `core/context/providers/FileContextProvider.ts` → `core/context/providers/CodebaseContextProvider.ts`.
- **Custom providers without subclassing:** `core/index.d.ts:217` defines `CustomContextProvider`, the config-friendly shape (`title` + `getContextItems`) Continue adapts into the same interface — proof the pattern accepts external plugins, not just built-ins.
- **Where items are consumed:** trace a returned `ContextItem` (`core/index.d.ts:459`) into the prompt to see the payoff of the uniform return type.
- **Our chapter doc:** `docs/en/s04-context-providers.md` walks the Go implementation section by section.
- **Sibling appendix:** `docs/en/appendix-b-upstream-map.md` is the file-to-session table for diffing every chapter against its upstream source.
- **The design principle:** read "open/closed principle" and "dependency injection" — this appendix is a single, concrete worked example of both.
