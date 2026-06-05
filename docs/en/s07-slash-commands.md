---
title: "s07 · Slash commands & prompt composition"
chapter: 7
slug: s07-slash-commands
est_read_min: 11
---

# s07 · Slash commands & prompt composition

> What this teaches: the `/command` system — how `/edit`, `/commit`, and custom commands are a *registry of prompt composers*, not a hard-coded `if`. One `Command` interface, a map-based registry that resolves `/name`, a parser that forks "command vs. chat", and the split between commands that only *compose* a prompt and commands that compose *and* stream a reply. It gets its own chapter because this is where Continue turns a templated workflow into a first-class, user-extensible verb.

---

## Problem

By s06 the chat loop can call tools and continue as an agent. But free chat and tool-calling both start from the user's raw words. Real assistants also ship *verbs*: `/edit "make it async"`, `/commit`, `/share`, `/test`. Each runs a fixed workflow — pull in some context, wrap it in a task-specific prompt template, and (sometimes) drive the model a particular way — that is *distinct* from open-ended conversation.

The naive way is a branch in the chat handler: `if line.startsWith("/edit") { … } else if "/commit" { … }`. That rots exactly the way the s04 context `switch` did: every new command edits the same function, the dispatcher tangles prompt-building with model-calling, and a user can't add `/standup` without forking the core. Continue lets commands come from JSON, prompt files, rule blocks, *and* MCP servers — dozens of them, many user-defined. The chapter's question: how do you make `/name` a registered, composable unit so adding one is a `Register` call (or a few lines of YAML), not surgery on the dispatcher?

## Solution

Make every command implement **one interface** and resolve them through **one registry**, just like s04's context providers — but where a provider *returns context*, a command *composes a prompt* (and may stream a reply). A `Command` exposes `Name()` (the `/` handle), a help string, and the one method that matters — `Run(ctx, input, cctx) (<-chan StreamChunk, error)`. `ParseSlash` splits `/name args` off the line and, crucially, reports "not a command" so a plain line falls through to chat. `Dispatch` resolves the name and runs it; an unknown `/name` is a clean error.

Three design decisions carry the chapter:

1. **The registry depends only on the interface.** Adding `/share` means one implementer and one `Register` — the dispatch path never changes. Open for extension, closed for modification.
2. **Compose-only vs. compose-and-call, behind one signature.** `/edit` builds the edit prompt and *returns* it (the model call is a later stage's job); `/commit` builds a prompt and *streams it through the LLM*. Both satisfy `Run() -> <-chan StreamChunk`, so the caller drains them identically — a single-chunk stream is just the degenerate case of a token stream.
3. **Declarative commands need no Go.** A `SlashCommand { name, description, prompt }` from config is bridged to a runnable command via `convertCustomCommand`, with `{{input}}` / `{{context}}` interpolated at run time — the user adds a verb in YAML.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  user line:  "/edit make add variadic"                       │
│        │                                                      │
│        ▼  ParseSlash         ("edit", "make add variadic", ok)│
│        │   └─ not "/"? → ok=false → fall through to chat (s01)│
│        ▼  Registry.Resolve(name)   (map[string]Command)      │
│   /edit ───► EditCommand.Run(input, cctx)                    │
│        │        compose: [context items] + frame + input     │
│        ▼                                                      │
│   <-chan StreamChunk ──► drain ──► stdout                     │
│   (/commit's Run streams the SAME channel from llm.StreamChat)│
└──────────────────────────────────────────────────────────────┘
```

The core ~40 lines (excerpt from [`agents/s07-slash-commands/slash.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s07-slash-commands/slash.go)):

```go
// ParseSlash splits a user line into a command name and its arguments. A slash
// command is only recognized when the line *starts* with "/".
func ParseSlash(line string) (name, input string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "/") {
		return "", line, false // not a command — caller streams it as chat
	}
	body := strings.TrimPrefix(trimmed, "/")
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		name, input = body[:i], strings.TrimSpace(body[i+1:])
	} else {
		name = body
	}
	if name == "" {
		return "", line, false // a bare "/" is not a command
	}
	return name, input, true
}

// Dispatch is the Go mirror of streamChat.ts's legacy-slash-command branch:
// parse, resolve, run; an unknown "/name" is a clean error, not a panic.
func (r *Registry) Dispatch(ctx context.Context, line string, cctx CommandContext) (out <-chan StreamChunk, ok bool, err error) {
	name, input, isSlash := ParseSlash(line)
	if !isSlash {
		return nil, false, nil // caller streams this as a normal chat turn
	}
	cmd, found := r.Resolve(name)
	if !found {
		return nil, true, fmt.Errorf("unknown slash command /%s (try /help)", name)
	}
	cctx.Input = input
	ch, runErr := cmd.Run(ctx, input, cctx)
	return ch, true, runErr
}
```

**Four non-obvious points**:

1. **`Dispatch` returns three values for a reason.** `(ch, ok, err)`: `ok=false` means "not slash-shaped — go stream it as chat" (the `else` branch upstream); `ok=true` with `err` means "it *was* a command but unknown/failed". Collapsing these would lose the distinction the dispatcher needs.
2. **Compose-only is a one-element stream.** `/edit` returns `streamString(prompt)` — a channel with one chunk, then closed. The caller's `drain` loop can't tell it apart from `/commit`'s live token stream, which is the whole point: one consumer, two producers.
3. **The leading slash is stripped once, at the edge.** `Register` and `Resolve` both `TrimPrefix(name, "/")`, so a command can be named `"edit"` or `"/edit"` and the YAML path (`/summarize`) just works — mirroring `convertCustomCommandToSlashCommand`'s `name.substring(1)`.
4. **Context items are folded in *before* the instruction.** `renderContext` emits one `// Name — Description` block per item ahead of the task frame, so the model edits real code, not a description of it — the same attributed-block shape s04 produced.

## What Changed (vs. s06)

s06 made the chat loop an *agent* loop that executes tools. s07 adds a sibling entry point *ahead* of the loop: a `/name` line is intercepted, composed into a task-specific prompt, and run — only then (for compose-and-call commands) does it reach the model.

```diff
  // s06: every line went to the agent loop as a raw user message.
- messages := []Message{ textMessage("user", line) }
- stream, _ := agent.Run(ctx, messages)   // tool-calling loop

  // s07: a "/name" line is a registered command first; plain lines still chat.
+ reg := NewRegistry()
+ reg.Register(EditCommand{})              // compose-only
+ reg.Register(CommitCommand{})            // compose-and-call (streams)
+ reg.Register(convertCustomCommand(spec, llm)) // YAML-defined, no Go
+ ch, isSlash, err := reg.Dispatch(ctx, line, cctx)
+ if !isSlash {                            // not a command → s01 free-chat path
+     ch, _ = llm.StreamChat(ctx, []Message{textMessage("user", line)})
+ }
+ drain(ch)
```

The new vocabulary is `Command` (the contract), `Registry` (discovery), `ParseSlash`/`Dispatch` (the fork), and the declarative `SlashCommand` bridged by `convertCustomCommand`. Semantically: input is no longer *uniformly* a chat turn — it's first checked for a command verb, and a command composes its own prompt from context + args before (optionally) calling the model. This is the layer that reuses s04's context items and s02's provider without either being imported.

## Try It

```bash
cd agents/s07-slash-commands

# List the registered commands.
go run . -list

# Compose-only: /edit prints the edit prompt it builds (no model call).
echo '/edit make add variadic' | go run .

# Compose-and-call: /commit builds a prompt and streams the reply.
echo '/commit' | go run .

# A custom, YAML-style command — defined in config, no Go per command.
echo '/summarize the quick brown fox' | go run .

# Not a slash command → the line streams as ordinary chat.
echo 'hello there friend' | go run .

# Tests (offline, hermetic — the FakeProvider echoes the composed prompt):
go test -v ./...
```

Expected output shape:

```
$ echo '/edit make add variadic' | go run .
// main.go — the current file
```go
func add(a, b int) int { return a + b }
```

Rewrite the code above to satisfy this request, and reply with only the new code:
make add variadic
```

`/commit`, `/summarize`, and any non-slash line stream through the offline `FakeProvider` (prefixed `echo:`); a real provider would stream a reply instead. An unknown `/name` prints `error: unknown slash command /nope (try /help)` to stderr and the REPL keeps going. Exit code 0; no API key needed.

## Upstream Source Reading

Continue's slash-command layer is three small pieces. `convertCustomCommandToSlashCommand` (`core/commands/slash/customSlashCommand.ts`) normalizes a declarative command — its only logic is stripping a leading `/`. The dispatch *branch* lives inside `llmStreamChat` (`core/llm/streamChat.ts`): it resolves the command by name, calls its `run({ input, llm, contextItems, … })` async generator, and re-yields each delta as an assistant chunk — with the `else` arm being plain chat. The built-ins (`built-in-legacy/cmd.ts`, `commit.ts`, `share.ts`) are the runnable `{ name, description, run }` objects. The biggest difference: upstream models `run` as an async generator and threads an `AbortSignal` + a big `extras` bundle; we model it as `Run(ctx, input, cctx) -> <-chan StreamChunk` and keep only the three dependencies that teach the idea.

```upstream:core/llm/streamChat.ts#L54-L115
if (legacySlashCommandData) {
  const { command, contextItems, historyIndex, input, selectedCode } =
    legacySlashCommandData;

  // Resolve "/name" → command (linear .find(); we use a map for O(1)).
  const slashCommand = config.slashCommands?.find(
    (sc) => sc.name === command.name,
  );
  if (!slashCommand) {
    throw new Error(`Unknown slash command ${command.name}`); // clean error
  }
  if (!slashCommand.run) {
    throw new Error(`Slash command not found`);
  }

  // Hand the command its dependency bundle, then drive its generator.
  // Our CommandContext keeps Input, ContextItems, LLM from this list.
  const gen = slashCommand.run({
    input,          // the text after "/name"
    history: messages,
    llm: model,     // the command may stream through this
    contextItems,   // folded into the composed prompt (s04's output)
    params: command.params,
    ide,
    selectedCode,
    config,
    completionOptions,
    abortController, // cancellation → our ctx context.Context
  });

  // Re-yield each delta as an assistant chunk == our drain() over the channel.
  let next = await gen.next();
  while (!next.done) {
    if (abortController.signal.aborted) break;
    if (next.value) {
      yield { role: "assistant", content: next.value };
    }
    next = await gen.next();
  }
  return next.value;
} else {
  // ELSE: not a command → plain chat (the s01 path). Our ParseSlash returns
  // ok=false here and the caller streams the raw line instead.
  const gen = model.streamChat(messages, abortController.signal, completionOptions);
  // … re-yield chunks (elided) …
}
```

**Reading notes**:

- **Upstream's dispatch is a *branch*, not a method.** The slash-command fork lives inline in `llmStreamChat`. We extract it into `Registry.Dispatch` so the parser, the registry, and the fork are testable in isolation — same control flow, better seams.
- **`run` is an async generator; we use a channel.** Upstream `yield`s strings/deltas and the loop re-yields them; our `Run` returns `<-chan StreamChunk` and `drain` ranges over it. This is the same AsyncGenerator→channel decision documented in s01.
- **The `extras` bundle we trimmed.** Upstream hands `run` ten-plus fields (`ide`, `selectedCode`, `params`, `fetch`, `addContextItem`, …). Our `CommandContext` keeps `Input`, `ContextItems`, and `LLM` — the three a teaching command actually uses; the rest are IDE plumbing.
- **Compose-only is upstream's `cmd`/`commit` minus the model call.** `built-in-legacy/cmd.ts` composes a prompt *and* streams (`llm.streamComplete`). Our `/commit` mirrors that; our `/edit` deliberately stops at the composed prompt because applying the edit is s09's job — a clean "correct but incomplete" cut.
- **An unknown command is a clean error both places.** Upstream `throw new Error("Unknown slash command …")`; we return `fmt.Errorf("unknown slash command /%s …")` and let the REPL keep running. Neither panics — a bad verb must not kill the session.

**Read further**: start at `core/commands/slash/customSlashCommand.ts` → `convertCustomCommandToSlashCommand`, follow the resolved command into `core/llm/streamChat.ts`'s dispatch branch (L54), then read one runnable built-in like `core/commands/slash/built-in-legacy/cmd.ts`. Finally glance at `mcpSlashCommand.ts` to see a command sourced from a server. That trace is the real-source map for s07 → s09 (edit apply) → s10 (MCP).

---

**Next**: s08 leaves chat behind for the autocomplete path — a fill-in-the-middle (FIM) prompt built from prefix *and* suffix, with a streaming-filter pipeline instead of a composed chat turn.
