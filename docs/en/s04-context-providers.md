---
title: "s04 · Context providers (@-mention plugins)"
chapter: 4
slug: s04-context-providers
est_read_min: 11
---

# s04 · Context providers (@-mention plugins)

> What this teaches: the `@`-mention plugin system — how `@file` and `@codebase` are a *registry of interface implementers*, not a `switch`. One `ContextProvider` contract, a map-based registry that resolves `@name`, and a parser that turns directives into injected prompt context. It gets its own chapter because this is Continue's extensibility seam: every new knowledge source plugs in here.

---

## Problem

By s03 we can load a config, pick a model by role, and stream a reply. But the model only knows what's in the message we send it. Real coding assistants let the user *point at things*: `@file src/main.go`, `@currentDir .`, `@codebase "auth flow"`. Each of those pulls in different content from a different source — a file from disk, a directory listing, an embed-and-rank search.

The naive way to support them is a `switch mention { case "file": …; case "codebase": … }`. That works for three, rots at thirty: every new source edits the same function, the dispatcher grows tendrils into file I/O and embeddings, and you can't add a provider without forking the core. Continue ships *40+* context providers. The chapter's question is: how do you make adding the 41st a one-line change instead of surgery on a dispatcher?

## Solution

Make every `@`-source implement **one interface** and discover them through **one registry**. A `ContextProvider` exposes a `Name()` (the `@` handle), a couple of labels, and the only method that matters — `GetContextItems(ctx, query) ([]ContextItem, error)`. The registry is a `map[string]ContextProvider`; resolving `@name` is a map lookup. A parser pulls `name + query` out of the user's line; `Enrich` dispatches each mention, collects the returned `ContextItem`s, and prepends them to the prompt ahead of the user's actual question.

Three design decisions carry the chapter:

1. **The registry depends only on the interface.** Adding `@web` means writing one `GetContextItems` and one `Register` call. The dispatch path never changes — open for extension, closed for modification.
2. **Lookup is by handle, O(1), and collisions are caught.** A `map` keyed by `Name()` resolves instantly; a duplicate `Register` returns an error instead of silently shadowing the first provider.
3. **Enrichment is non-fatal.** A typo'd `@nosuch` records a warning and is skipped — a bad directive must never abort the chat. This mirrors upstream's "config errors use defaults" philosophy.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  user line:  "summarize @file main.go and @currentDir ."     │
│        │                                                      │
│        ▼  ParseMentions                                       │
│   [{file, main.go}, {currentDir, .}]   + residual "summarize"│
│        │                                                      │
│        ▼  Registry.Resolve(name)   (map[string]Provider)     │
│   @file ───► FileContextProvider.GetContextItems("main.go")  │
│   @currentDir ─► CurrentDirContextProvider.GetContextItems(".")│
│        │                                                      │
│        ▼  BuildPrompt                                         │
│   [system: main.go ```…```] [system: dir listing] [user: …]  │
└──────────────────────────────────────────────────────────────┘
```

The core 40-odd lines (excerpt from [`agents/s04-context-providers/context.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s04-context-providers/context.go)):

```go
// Registry holds the set of available context providers, keyed by @name.
type Registry struct {
	providers map[string]ContextProvider
}

// Register adds a provider under its Name(); a duplicate is an error, not a
// silent clobber.
func (r *Registry) Register(p ContextProvider) error {
	name := p.Name()
	if name == "" {
		return fmt.Errorf("context provider has empty name")
	}
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("context provider %q already registered", name)
	}
	r.providers[name] = p
	return nil
}

// Resolve looks up a provider by the name typed after `@` (comma-ok).
func (r *Registry) Resolve(name string) (ContextProvider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// Enrich parses the line, runs each resolved provider, and composes the
// messages: one system block per ContextItem, then the user's residual text.
func (r *Registry) Enrich(ctx context.Context, line string) (EnrichedPrompt, error) {
	mentions, residual := ParseMentions(line)
	var out EnrichedPrompt
	for _, m := range mentions {
		provider, ok := r.Resolve(m.Name)
		if !ok {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("no context provider named @%s (skipped)", m.Name))
			continue
		}
		items, err := provider.GetContextItems(ctx, m.Query)
		if err != nil {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("@%s failed: %v (skipped)", m.Name, err))
			continue
		}
		out.Items = append(out.Items, items...)
	}
	out.Messages = BuildPrompt(out.Items, residual)
	return out, nil
}
```

**Four non-obvious points**:

1. **The interface is the whole API.** `Registry`, `ParseMentions`, and `Enrich` never name a concrete provider — they only touch `ContextProvider`. That's why `providers.go` can be deleted and rewritten without touching `context.go`. Upstream achieves the same with `BaseContextProvider` + the `Providers[]` array of *classes*.
2. **Resolution is comma-ok, not error-throwing.** `Resolve` returns `(provider, bool)` so the caller can tell "no such `@name`" apart from "a provider that legitimately returned zero items". `Enrich` turns the former into a warning, not a failure.
3. **`@name` parsing rejects email addresses.** A mention only starts at an `@` that begins the line or follows whitespace, so `a@b.com` is left as prose. The query is the single token after the handle (the path/arg), which lets two mentions share one line.
4. **Each `ContextItem` becomes its own `system` block.** `BuildPrompt` emits one clearly-delimited message per item (with a `Name — Description` header) and the user's question last — so the model sees attributed context, not a soup.

## What Changed (vs. s03)

s03 stopped at "load config → select a model". s04 inserts a **pluggable input-enrichment layer** between the user's line and the chat call:

```diff
  // s03: the user's text went straight to the model.
- messages := []Message{ textMessage("user", userLine) }
- stream, _ := selectedModel.StreamChat(ctx, messages)

  // s04: parse @-mentions, run providers, prepend their context first.
+ reg := NewRegistry()
+ reg.Register(NewFileContextProvider(dir))
+ reg.Register(NewCurrentDirContextProvider(dir))
+ enriched, _ := reg.Enrich(ctx, userLine)   // []system context + [user] residual
+ // enriched.Messages would feed s01's Chat(); enriched.Warnings → stderr
```

The new vocabulary is `ContextProvider` (the contract), `Registry` (discovery), and `ContextItem` (the unit of injected context). Semantically: the chat loop no longer sees the *raw* user line — it sees a line that's been parsed for directives, with each directive's content resolved by an independent plugin and prepended as context. This is the layer s05 (`@codebase` backed by retrieval) and s07 (slash-command prompt composition) build on.

## Try It

```bash
cd agents/s04-context-providers

# See the registered providers.
go run . -list

# Resolve one @file mention; print the prompt it composes.
go run . "summarize @file provider.go"

# Two mentions in one line — each becomes its own context block.
go run . "compare @file go.mod and @currentDir ."

# Unknown @name → warning on stderr, skipped (non-fatal).
go run . "hello @nope there"

# Tests (offline, hermetic — every file is under t.TempDir()):
go test -v ./...
```

Expected output shape:

```
$ go run . "summarize @file go.mod"
Resolved 1 context item(s) from 1 mention(s).

[system]
go.mod — go.mod
```go.mod
module learn-continue/s04

go 1.23
```

[user]
summarize
```

An unknown provider prints `warning: no context provider named @nope (skipped)` to stderr and still composes the `[user]` block. Exit code 0; tests need no API key.

## Upstream Source Reading

Continue's equivalent lives in three small files. `BaseContextProvider` (`core/context/index.ts`) is the contract — one abstract method, `getContextItems(query, extras)`. The `Providers[]` array (`core/context/providers/index.ts`) is the registry, searched by `contextProviderClassFromName`. `FileContextProvider.ts` is the simplest real implementer. The biggest difference: upstream hands each provider an `extras` dependency bundle (ide, llm, embeddings, reranker) at call time so providers stay stateless; our s04 providers read the filesystem directly and reintroduce that dependency in s05.

```upstream:core/context/index.ts#L10-L38
export abstract class BaseContextProvider implements IContextProvider {
  options: { [key: string]: any };

  constructor(options: { [key: string]: any }) {
    this.options = options;
  }

  // Class-static metadata: { title, displayTitle, type, ... }.
  // `title` is the @name the user types; the registry matches on it.
  static description: ContextProviderDescription;

  get description(): ContextProviderDescription {
    return (this.constructor as any).description;
  }

  // THE one method every provider implements. `query` is the text after @name;
  // `extras` is a DI bundle (ide, llm, embeddings, reranker) passed in at call
  // time, so providers stay stateless. Our Go ContextProvider drops `extras`.
  abstract getContextItems(
    query: string,
    extras: ContextProviderExtras,
  ): Promise<ContextItem[]>;

  // The @-menu fuzzy-find list. Default empty; we omit it entirely in s04.
  async loadSubmenuItems(
    args: LoadSubmenuItemsArgs,
  ): Promise<ContextSubmenuItem[]> {
    return [];
  }

  get deprecationMessage(): string | null {
    return null;
  }
}
```

**Reading notes**:

- **One method, not many**: upstream's only abstract member is `getContextItems`; everything else (`description`, `loadSubmenuItems`, `deprecationMessage`) has a default. Our interface keeps `GetContextItems` central and folds `description` into three trivial getters.
- **`extras` is the dependency seam we deferred**: upstream injects `ide`, `llm`, `embeddings`, and `reranker` at call time. s04's providers don't need them (they read files directly); s05's `@codebase` is exactly where `embeddings` comes back.
- **Array scan vs. map lookup**: `contextProviderClassFromName` does `Providers.find(cls => cls.description.title === name)` — a linear scan. We use a `map[string]ContextProvider` for O(1) `Resolve`; identical semantics, the difference is just scale.
- **`description.type` ("submenu" vs "normal")**: upstream flags providers that need a fuzzy-find picker. We dropped the picker (`loadSubmenuItems`) entirely because s04 teaches the *getContextItems* contract, not the @-menu UI — a deliberate "correct but incomplete" cut.
- **The fenced `content` is copied verbatim**: `FileContextProvider.ts` returns `` `\`\`\`${path}\n${content}\n\`\`\`` `` — we keep the exact same fencing so the model receives a source-attributed block.

**Read further**: start at `core/context/index.ts` → `BaseContextProvider`, follow `getContextItems` into `core/context/providers/FolderContextProvider.ts` (its one-line body calls `retrieveContextItemsFromEmbeddings`), then `core/context/providers/MCPContextProvider.ts`. That trace is the real-source map for s04 → s05 (retrieval) → s10 (MCP).

---

**Next**: s05 backs the `@codebase` / `@folder` provider with a real chunk → embed → cosine-rank index, so a mention returns the *most relevant* snippets instead of a whole file.
