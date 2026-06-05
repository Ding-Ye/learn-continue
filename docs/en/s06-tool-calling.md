---
title: "s06 · Tool calling & execution"
chapter: 6
slug: s06-tool-calling
est_read_min: 12
---

# s06 · Tool calling & execution

> What this teaches: how a model's request to run a function actually becomes
> running code and a result fed back — the dispatcher (`callTool`) that parses
> args, looks the tool up by name, runs it, and catches every failure. It gets
> its own chapter because "parse → validate → dispatch → recover" is the contract
> that turns a chat loop into an *agent* loop.

---

## Problem

s05 made the assistant *better informed* — `@codebase` can now retrieve the right
snippets. But it still can only *talk*. Every prior chapter ends the same way: the
model streams text, we print it, done. A real coding agent has to *act* — read a
file it wasn't handed, list a directory to orient itself, run a command and read
the output — and then keep going with what it learned.

The model can't touch your filesystem directly; all it can do is *emit a request*:
a `tool_use` block that says "run `read_file` with `{"filepath":"main.go"}`". Some
code on our side has to receive that request, figure out which function it names,
turn the model's raw JSON string into real arguments, run the function, and hand
the result back as a `tool_result`. And every step of that is attacker-shaped: the
model picks the tool name (it can hallucinate one), it writes the JSON (it can
malform it), it chooses the arguments (it can omit a required one), and the tool
itself can fail at runtime. If any of those crashes the loop, the agent is
brittle. This chapter builds the dispatcher that makes it robust.

## Solution

Model the tool layer as three small pieces: a **`Tool` interface** (`Schema()`
advertises name + arg schema to the model; `Call()` runs it), a **registry** that
maps a name to a `Tool`, and a **`callTool` dispatcher** that ties them together
for one `tool_use` call. The dispatcher is where all the care lives — it parses,
validates, looks up, runs, and *never lets a failure escape as a panic*.

Three key decisions:

1. **A failed tool call is data, not an exception.** `callTool` returns a
   `ToolResult{ContextItems, ErrorMessage}` — never a Go `error`. Bad JSON, a
   missing arg, an unknown tool, a runtime failure: all become `ErrorMessage`, so
   the agent loop can feed "that failed because X" back to the model and let it
   retry. That recover-and-continue contract is the difference between an agent
   and a crash.
2. **Parsing is best-effort; validation is schema-driven.** `safeParseArgs` never
   throws — malformed JSON yields an empty map, which then flows into a
   `required`-field check that produces a precise "missing argument" message
   instead of a raw JSON-syntax error.
3. **The registry is a map, not a switch.** Upstream dispatches with a hand-written
   `switch (functionName)`; we use a `map[string]Tool`. Adding a tool becomes
   "register one value" — the dispatcher never changes (open/closed), and a user
   tool can shadow a built-in just by registering the same name.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  model emits      ToolCall{Name, Arguments:"{...}"}           │
│        │                                                       │
│        ▼                                                       │
│   callTool ──(1) safeParseArgs──▶ map[string]any              │
│        │   ──(2) reg.Get(name) ──▶ Tool | not found ──▶ err   │
│        │   ──(3) validateArgs ───▶ required ok? ────▶ err     │
│        │   ──(4) tool.Call(ctx, args) ─▶ items | runtime err  │
│        ▼                                                       │
│   ToolResult{ContextItems | ErrorMessage}                     │
│        │                                                       │
│        ▼                                                       │
│   ToolResultBlock ──▶ {type:tool_result, tool_use_id, body}   │
│        │                                                       │
│        ▼   appended to the conversation, loop continues       │
└──────────────────────────────────────────────────────────────┘
```

The core dispatcher (excerpt from [`agents/s06-tool-calling/calltool.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s06-tool-calling/calltool.go)):

```go
func callTool(ctx context.Context, reg *Registry, call ToolCall) ToolResult {
	// (1) Parse the raw blob. Never fails: worst case an empty map.
	args := safeParseArgs(call.Arguments)

	// (3) Resolve the tool. A hallucinated name is an error, not a panic.
	tool, ok := reg.Get(call.Name)
	if !ok {
		return ToolResult{ErrorMessage: fmt.Sprintf("tool %q not found", call.Name)}
	}

	// (2) Validate args against the schema's "required" list.
	if err := validateArgs(tool.Schema(), args); err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}

	// (4)+(5) Run it; a runtime error becomes an error message, empty items.
	items, err := tool.Call(ctx, args)
	if err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}
	return ToolResult{ContextItems: items}
}
```

**Four non-obvious points**:

1. **`callTool` returns no `error`.** The signature is `ToolResult`, period. This
   is intentional: in an agent loop a tool failure is the *normal* path the model
   recovers from, so it must be inspectable data (`ErrorMessage`), not a control-
   flow exception that unwinds the loop.
2. **Lookup happens before validation.** We resolve the tool first because
   validation needs the tool's `Schema().InputSchema["required"]` — you can't
   check required args without knowing which tool's contract applies.
3. **`safeParseArgs` swallows JSON errors on purpose.** Returning `{}` for
   malformed input isn't sloppy — it hands control to `validateArgs`, which knows
   the schema and can say "missing required argument `filepath`", which is far more
   actionable to the model than "unexpected token".
4. **The result is wrapped back into a `tool_result` block.** `ToolResultBlock`
   links the output to the originating `tool_use` via `tool_use_id`, so when the
   conversation grows the model knows exactly which call each result answers.

## What Changed (vs. s05)

```diff
- // s05: the loop ends at text. Search returns ContextItems we print.
- items := ix.Search(ctx, query, k)
- for _, it := range items { fmt.Println(it.Content) }

+ // s06: the model can ask to RUN something, and we run it + feed it back.
+ type Tool interface {
+ 	Schema() ToolSchema
+ 	Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error)
+ }
+ func callTool(ctx, reg, call ToolCall) ToolResult { /* parse→lookup→validate→run */ }
+ block := ToolResultBlock(call, callTool(ctx, reg, call)) // append, then loop again
```

The semantic shift: s05 (and every chapter before it) treats the model's output as
the *end* of a turn. s06 treats a `tool_use` block as the *middle* of a turn — the
model speaks, we execute, the result becomes new input, and the model speaks again.
That cycle is the agent loop. `ContextItem` reappears here, but now it's something a
tool *produces* by acting, not something a provider *retrieves* by reading.

## Try It

```bash
cd agents/s06-tool-calling

# Dispatch a scripted set of tool_use calls against a self-contained sample dir.
go run .

# Point the tools at a real workspace (read_file / ls / run_terminal_command
# all resolve relative paths under -root).
go run . -root .

# Tests (registry dispatch, arg parse, unknown tool, missing arg, result shape).
go test -v ./...
```

Expected output shape:

```
== registered tools ==
- ls: List files and folders in a given directory.
- read_file: Read the full contents of an existing file.
- run_terminal_command: Run a terminal command in the workspace directory and return its output.

== dispatch ==
[call_2] read_file -> ok
  tool_use_id=call_2
  hello, tools
[call_4] make_coffee -> error
  tool_use_id=call_4
  Error: tool "make_coffee" not found
[call_5] read_file -> error
  tool_use_id=call_5
  Error: missing required argument "filepath" for tool "read_file"
```

The two `error` lines are the point: a hallucinated tool and a missing argument
both produce an *error tool_result*, not a crash.

## Upstream Source Reading

Continue's dispatcher is `core/tools/callTool.ts`. Two functions matter:
`callBuiltInTool` (L187) is the name→implementation `switch`, and `callTool`
(L235) is the orchestrator that wraps it in the parse-and-catch contract. The
biggest difference from our version: upstream also routes `uri`-bearing tools to
HTTP/MCP servers (`callToolFromUri`) — we stub that branch out, because it's the
whole subject of s10.

```upstream:core/tools/callTool.ts#L235-L280
// Handles calls for core/non-client tools
// Returns an error context item if the tool call fails   ← failure is DATA
export async function callTool(
  tool: Tool,
  toolCall: ToolCall,
  extras: ToolExtras,
): Promise<{
  contextItems: ContextItem[];
  errorMessage: string | undefined;   // ← our ToolResult.ErrorMessage
  errorReason?: ContinueErrorReason;
  mcpUiState?: McpUiState;
}> {
  try {
    const args = safeParseToolCallArgs(toolCall);          // (1) best-effort parse
    const { contextItems, mcpUiState } = tool.uri
      ? await callToolFromUri(tool.uri, args, extras)      // (2a) HTTP/MCP — s10
      : {
          contextItems: await callBuiltInTool(             // (2b) built-in by name
            tool.function.name, args, extras,
          ),
        };
    if (tool.faviconUrl) {                                 // (3) cosmetic icon — dropped
      contextItems.forEach((item) => { item.icon = tool.faviconUrl; });
    }
    return { contextItems, errorMessage: undefined, mcpUiState };
  } catch (e) {
    // (4) THE catch: bad JSON, missing arg, unknown tool, runtime failure — all
    //     land here and become errorMessage. The loop never crashes.
    let errorMessage = `${e}`;
    let errorReason: ContinueErrorReason | undefined;
    if (e instanceof ContinueError) { errorMessage = e.message; errorReason = e.reason; }
    else if (e instanceof Error) { errorMessage = e.message; }
    return { contextItems: [], errorMessage, errorReason };
  }
}
```

**Reading notes**:

- **Failure is a return value, both places**: upstream's `{ contextItems: [],
  errorMessage }` is exactly our `ToolResult{ErrorMessage: ...}`. Neither throws
  out of the dispatcher, because the agent loop is built to react to errors.
- **`switch` vs map**: upstream's `callBuiltInTool` is a `switch (functionName)`
  with ~16 cases and a `default` that throws "not found". We use a registry map
  whose missing-key case is the same "not found" — but adding a tool never edits
  the dispatcher.
- **The `uri` branch is s10**: `tool.uri ? callToolFromUri(...)` is where MCP and
  HTTP tools route to a remote server. We deliberately omit it; lighting it up is
  exactly what s10 does, reusing this same `callTool`.
- **Typed `errorReason` we flatten**: upstream carries a `ContinueErrorReason`
  enum (e.g. `FileNotFound`) alongside the message; we keep only the string,
  because our recovery story is "tell the model", which only needs prose.
- **Arg validation is split upstream**: there's no central `validateArgs` — each
  impl calls `getStringArg`/`getNumberArg` which throw on a missing/empty arg. We
  lift the "is it present?" half into one schema-driven check, which keeps each
  tool shorter and the messages uniform; the type half stays per-arg, like theirs.

**Read further**: start at `core/tools/callTool.ts` → `callTool` (L235), follow
`safeParseToolCallArgs` into `core/tools/parseArgs.ts`, then read
`core/tools/builtIn.ts`'s `BuiltInToolNames` enum and a definition+implementation
pair like `definitions/readFile.ts` + `implementations/readFile.ts`. Finally,
`callToolFromUri` (L67) is the door into s10. That trace is the real-source map for
s06 → s10.

---

**Next**: s07 reuses this dispatch idea for a different trigger — instead of the
model emitting a `tool_use`, the *user* types a `/command`, and a slash-command
registry composes a templated prompt before handing back to the chat loop.
