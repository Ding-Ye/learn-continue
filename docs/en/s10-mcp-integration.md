---
title: "s10 · MCP integration & tool routing"
chapter: 10
slug: s10-mcp-integration
est_read_min: 13
---

# s10 · MCP integration & tool routing

> What this teaches: how an agent reaches tools that live *outside* the process,
> on a Model Context Protocol (MCP) server. We build a minimal MCP client over
> JSON-RPC 2.0 — `initialize`, `tools/list`, `tools/call` — discover a server's
> tools, and merge them into the local registry. It gets its own chapter (and
> closes the curriculum) because it is the most advanced integration: a tool is
> no longer Go code we own, it is a remote endpoint behind a protocol.

---

## Problem

s06 gave the agent a tool registry, but every tool was a local Go function we
wrote and compiled in. That ceiling is low: the interesting tools — a company's
internal search, a database gateway, a design-system server — belong to *other
teams* and *other processes*. You cannot fork your agent every time someone wants
to add a capability, and you certainly cannot link their code into your binary.

So the agent needs a way to discover and call tools it has never seen, owned by a
server it does not control, speaking a protocol both sides agreed on in advance.
That protocol is MCP, and underneath it is plain JSON-RPC 2.0. The pain this
chapter solves: **given a connection to an MCP server, find out what tools it
offers, advertise them to the model as if they were local, and route the model's
calls back to the server** — all without the dispatcher, the registry, or the
model knowing that some tools are remote.

## Solution

Treat MCP as three request/response round trips and one seam. The round trips:
`initialize` (a handshake where both sides state their protocol version),
`tools/list` (the server returns its tools as JSON), and `tools/call` (invoke one
by name). The seam is a `Transport` interface with a single `Send` method — it
hides whether the bytes travel over stdio, HTTP, or, in our hermetic tests, an
in-process channel. Discovery ends by *mapping* each remote tool into the same
`ToolSchema` the model already consumes, so from that moment a remote tool is
indistinguishable from a built-in.

Three key decisions:

1. **JSON-RPC 2.0, modeled exactly.** A request is `{jsonrpc, id, method,
   params}`; a response is `{jsonrpc, id, result}` *or* `{jsonrpc, id, error}`.
   The `id` (not arrival order) correlates them. We model both envelopes and
   centralize the round trip in one `call` method, so id management and
   error-vs-result discrimination are written once.
2. **The transport is the only thing tests fake.** `McpClient` depends on the
   `Transport` interface and nothing else. Upstream that is a child process over
   stdio; here it is `inProcTransport`, which still *serializes* the request to
   JSON and back — so the bytes take a real round trip and a malformed request
   produces a genuine `-32700` parse error, not a no-op.
3. **A remote tool satisfies the local `Tool` interface.** `mcpTool` wraps a
   discovered schema plus the client, and its `Call` forwards over JSON-RPC. The
   registry holds it beside built-ins; the dispatcher calls `Tool.Call` and never
   learns which is which. That polymorphism is the whole payoff.

## How It Works

```ascii-anim frames=2
┌────────────────────────────────────────────────────────────────┐
│  CLIENT (McpClient)                  SERVER (FakeMCPServer)      │
│                                                                  │
│  Initialize ──── {id:1, "initialize"} ───────▶  handshake       │
│             ◀─── {id:1, result:{version}} ────                   │
│                                                                  │
│  ListTools  ──── {id:2, "tools/list"} ───────▶  catalog()       │
│             ◀─── {id:2, result:{tools[]}} ────                   │
│                  │ map each → ToolSchema                         │
│                  ▼ Registry.Register(mcpTool)                    │
│                                                                  │
│  CallTool   ──── {id:3, "tools/call",  ──────▶  run tool        │
│                   name,arguments} ────────────                   │
│             ◀─── {id:3, result:{content[]}} ─  (or error)       │
│                  │ content[] → []ContextItem                     │
│  unknown method ─────────────────────────────▶ -32601 error     │
└────────────────────────────────────────────────────────────────┘
```

The core round trip + the call path (excerpt from [`agents/s10-mcp-integration/mcp.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/mcp/MCPConnection.ts)):

```go
// call is the one place a JSON-RPC round trip happens: stamp the next id, send,
// then validate the envelope (matching id, no error) before handing Result back.
func (c *McpClient) call(ctx context.Context, method string, params map[string]interface{}) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID

	resp, err := c.transport.Send(ctx, JSONRPCRequest{
		JSONRPC: jsonRPCVersion, ID: id, Method: method, Params: params,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp %q transport error: %w", method, err)
	}
	if resp.Error != nil { // a JSON-RPC error object is a real failure
		return nil, fmt.Errorf("mcp %q rpc error %d: %s", method, resp.Error.Code, resp.Error.Message)
	}
	if resp.ID != id { // id must match what we sent, or the wires crossed
		return nil, fmt.Errorf("mcp %q id mismatch: sent %d got %d", method, id, resp.ID)
	}
	return resp.Result, nil
}

// CallTool invokes one tool and returns its output as ContextItems. Two failure
// modes are kept distinct: a JSON-RPC error (handled in call) vs. isError:true,
// where the tool ran but failed — we convert the latter to a Go error.
func (c *McpClient) CallTool(ctx context.Context, name string, args map[string]interface{}) ([]ContextItem, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]interface{}{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcp tools/call %q: bad result: %w", name, err)
	}
	if res.IsError { // server ran the tool and it reported failure
		return nil, fmt.Errorf("mcp tool %q failed: %s", name, joinTextContent(res.Content))
	}
	items := make([]ContextItem, 0, len(res.Content))
	for _, ct := range res.Content {
		if ct.Type == "text" {
			items = append(items, ContextItem{Name: c.serverID + "/" + name, Description: "MCP tool output", Content: ct.Text})
		} else { // surface, never silently drop, an unsupported content type
			items = append(items, ContextItem{Name: c.serverID + "/" + name, Description: "MCP item (unsupported type)", Content: fmt.Sprintf("[unsupported content type %q]", ct.Type)})
		}
	}
	return items, nil
}
```

**Four non-obvious points**:

1. **The `id` is the correlation key, not arrival order.** JSON-RPC permits
   out-of-order replies, so `call` checks `resp.ID == id` and refuses to trust a
   payload whose id does not match. With one in-flight request at a time it is
   belt-and-suspenders, but it is the contract a real concurrent transport relies
   on.
2. **Two distinct failure channels.** A `-32601`/`-32700` JSON-RPC *error object*
   means the call itself failed (handled in `call`); an `isError:true` *result*
   means the tool ran but failed (handled in `CallTool`). Collapsing them would
   lose the difference between "this server has no such method" and "the file you
   asked for does not exist" — both surface as Go errors, but for different
   reasons.
3. **The MCP→model rename happens at the boundary.** The server returns
   `inputSchema`; `ListTools` (not shown) copies it into `ToolSchema.InputSchema`
   (JSON tag `input_schema`). That one rename is the entire translation between
   the MCP wire and the Anthropic-shaped schema the model reads.
4. **Unsupported content is surfaced, not dropped.** A non-`text` content item
   becomes a visible note rather than a silent gap — mirroring upstream, which
   pushes an explanatory `ContextItem` for unsupported item types instead of
   discarding them.

## What Changed (vs. s09)

s09 turned model output into structured, applyable edits — still entirely local.
s10 changes *where a tool lives*: the registry now also holds tools that execute
on another process behind JSON-RPC.

```diff
 // s06/s09: every tool is a local Go function, registered directly.
-reg.Register(&readFileTool{}) // Call() runs Go code in-process

 // s10: discover a remote server's tools and merge them — same registry,
 // same Tool interface, but Call() is now a JSON-RPC round trip.
+client := NewMcpClient("demo-fs", transport) // transport hides stdio/HTTP/in-proc
+n, err := MergeMCPTools(ctx, reg, client)     // initialize → tools/list → register
+// each registered tool is an *mcpTool whose Call() forwards over the wire:
+func (t *mcpTool) Call(ctx, input) ([]ContextItem, error) {
+    return t.client.CallTool(ctx, t.schema.Name, input) // routed to the server
+}
```

The semantic difference: in s06 the agent's capabilities were fixed at compile
time; in s10 they are discovered at *connect* time. `MergeMCPTools` is the new
verb — handshake, list, wrap each remote tool as an `mcpTool`, register — and
because `mcpTool` implements the same `Tool` interface, nothing downstream
changes. The agent's tool surface becomes open-ended without forking the agent.

## Try It

```bash
cd agents/s10-mcp-integration

# Stand up the in-process MCP server, discover + merge its tools, call two.
# No API key, no network, no subprocess.
go run .

# Tests: fully offline via the in-process transport (no sockets).
GOWORK=off go test -v ./...
```

Expected output shape:

```
$ go run .
connected to MCP server "demo-fs", discovered 2 tools
registry now exposes:
  - add: Add two numbers and return the sum.
  - echo: Echo the provided text back to the caller.
call "echo" -> hello from MCP over JSON-RPC
call "add" -> 5

# Deterministic: in-process server, no model → same output every run, exit 0.
# go test → PASS (8 tests): handshake, list→ToolSchema, call→result,
#   unknown method (-32601), malformed request (-32700), tool-level error,
#   merge-into-registry, context cancellation.
```

## Upstream Source Reading

In continue, one `MCPConnection` wraps the official SDK `Client`. After
`connectClient` (L122) picks a transport and connects, it discovers what the
server offers: it reads `getServerCapabilities()` and, for each capability
present, calls the matching list method. The excerpt below (L289-357) is that
discovery block — and note the comments, which map each MCP concept onto a
continue concept: Resources → Context Providers, Tools → Tools, Prompts → Slash
commands. Our `ListTools` is the `tools` arm of this, and our `CallTool` mirrors
the `mcp:` route in `callTool.ts` (L67-185).

```upstream:core/context/mcp/MCPConnection.ts#L289-L357
              const capabilities = this.client.getServerCapabilities();

              // Resources <—> Context Provider
              if (capabilities?.resources) {
                try {
                  const { resources } = await this.client.listResources(
                    {},
                    { signal: timeoutController.signal }, // every list call is abortable
                  );
                  this.resources = resources;            // cached, surfaced as context
                } catch (e) {
                  // one capability failing does NOT fail the whole connection
                  let errorMessage = `Error loading resources for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
                // resource templates elided ...
              }

              // Tools <—> Tools  ← our ListTools mirrors this arm
              if (capabilities?.tools) {
                try {
                  const { tools } = await this.client.listTools(
                    {},
                    { signal: timeoutController.signal },
                  );
                  this.tools = tools; // each {name, description, inputSchema} → our ToolSchema
                } catch (e) {
                  let errorMessage = `Error loading tools for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
              }

              // Prompts <—> Slash commands
              if (capabilities?.prompts) {
                try {
                  const { prompts } = await this.client.listPrompts(
                    {},
                    { signal: timeoutController.signal },
                  );
                  this.prompts = prompts; // become user-invokable /commands
                } catch (e) {
                  let errorMessage = `Error loading prompts for MCP Server ${this.options.name}`;
                  if (e instanceof Error) errorMessage += `: ${e.message}`;
                  this.errors.push(errorMessage);
                }
              }
```

(Permalink: [`MCPConnection.ts#L289-L357`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/mcp/MCPConnection.ts#L289-L357).)

**Reading notes**:

- **Capability-gated vs. always-call**: upstream only calls `listTools` if
  `capabilities?.tools` is set — it asks for exactly what the server advertised.
  Our mini skips the gate and always calls `tools/list` (the fake always has
  tools); the handshake we do via `Initialize` is where a fuller client would
  read those capabilities.
- **Three list methods vs. one**: upstream discovers resources, tools, *and*
  prompts (each maps to a different continue subsystem). We implement only
  `tools/list` — resources and prompts are out of scope for routing tool calls,
  which is this chapter's focus.
- **Per-capability error isolation**: upstream catches a failure to list one
  capability and records it in `this.errors`, then keeps going. We let a
  `tools/list` error propagate from `ListTools` instead — with a single method
  the simpler contract is clearer, and the test asserts on it.
- **The transport edge case**: upstream's real transport spawns a child process
  (`constructStdioTransport`, L556) and can hit `spawn ENOENT` when the command
  is missing; it turns that into a friendly "install the CLI" message. We have no
  process to spawn, so our equivalent edge case is "request won't serialize" →
  `-32700`, exercised by `TestMalformedRequestError`.
- **Something we keep "correct but imperfect"**: we hold a single `McpClient`
  rather than a `Map<id, connection>` pool (`MCPManagerSingleton`, L10). For one
  server that is enough to teach routing; the `serverID` field is the hook a
  multi-server pool would key on, and `callTool.ts`'s `decodeMCPToolUri` (L56)
  shows where the id comes from in the real router.

**Read further**: start at `core/context/mcp/MCPConnection.ts` → `connectClient`
(L122), read the discovery block (L289-357) above, then follow
`core/context/mcp/MCPManagerSingleton.ts` → `connections` (L10) and
`getConnection` (L49) to see connection pooling, and finish in
`core/tools/callTool.ts` → `callToolFromUri` (L67), whose `mcp:` arm (L87-113)
decodes `mcp://id/tool`, finds the connection, and calls it. That trace —
connect → pool → route — is the real-source map for s10.

---

**Next**: this is the final chapter of the core arc. The capstone
`s_full-integration` wires s01-s10 into one agent REPL: config resolves the
model (s03), `@`-mentions and `/`-commands enrich the prompt (s04/s07) with
`@codebase` backed by the index (s05), the reply streams via the provider
(s01/s02), `tool_use` blocks dispatch to local built-ins (s06) or route `mcp://`
tools through this chapter's client (s10), and edits apply as a streaming diff
(s09).
