package main

// provider.go — the small slice of shared types this chapter needs. Each
// learn-continue session is a standalone Go module and redeclares only the
// canonical types it uses (no shared import path), so this file is the s10 copy
// of the curriculum's "Shared types catalog".
//
// s10 is the capstone: tools are no longer only *local* built-ins (s06) — some
// live behind the Model Context Protocol (MCP) on an external server. continue
// connects to those servers, asks each one "what tools do you have?"
// (tools/list), and merges the answers into the same tool registry the model
// sees. When the model then asks to run one, the call is routed over JSON-RPC to
// the owning server (tools/call). This file declares the wire vocabulary shared
// across s06→s10: a ToolSchema (what we advertise to the model) and a Tool (what
// we can actually run). mcp.go adds the JSON-RPC layer that makes a *remote* tool
// satisfy that same local Tool interface.
//
// FIDELITY GAP. Real continue speaks MCP through the official
// @modelcontextprotocol/sdk Client over four transports (stdio, SSE,
// streamable-HTTP, websocket) with OAuth, timeouts, capability negotiation,
// resources, prompts, and notification handlers (see core/context/mcp/
// MCPConnection.ts). We keep the *shape* — initialize → list → call over
// JSON-RPC 2.0 — but the only transport is an in-process Go channel pair
// (inProcTransport in fakeserver.go), so `go test` runs with zero network and
// zero child processes. tools/list and tools/call are the two methods we
// implement; everything else (prompts, resources, auth) is dropped.

import "context"

// ToolSchema — the function definition advertised to the model so it knows a
// tool exists and what arguments it takes (core/index.d.ts Tool.function, L1134).
// This is the bridge type of the whole chapter: an MCP server returns its tools
// as a JSON array, ListTools maps each one *into* a ToolSchema, and from that
// point on a remote tool is indistinguishable from a local one to the registry
// and the model. InputSchema is a JSON-Schema fragment
// ({"type":"object","required":[...],"properties":{...}}) — on the MCP wire the
// same shape arrives under the key "inputSchema" (see mcp.go mcpToolDef).
type ToolSchema struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

// ContextItem — one snippet a tool produces (core/index.d.ts ContextItem, L459).
// A tool's textual output is wrapped in one of these so the result shape matches
// what the rest of the engine already consumes. CallTool (mcp.go) turns each
// "text" item in an MCP tools/call result into one ContextItem, mirroring how
// upstream callToolFromUri builds ContextItems from response.content
// (callTool.ts L144-180).
type ContextItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	URI         string `json:"uri,omitempty"`
}

// Tool — an executable tool (core/tools/callTool.ts callBuiltInTool, L187-230).
// Schema() advertises name + arg schema to the model; Call() runs the tool
// against already-parsed args and returns ContextItems. Keeping the signature
// identical to s06 is the point: mcpTool (mcp.go) implements this interface by
// forwarding Call over JSON-RPC, so a Registry can hold local and remote tools
// side by side and the dispatcher never needs to know which is which. ctx is
// threaded so an in-flight remote call can honor cancellation.
type Tool interface {
	Schema() ToolSchema
	Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error)
}

// Registry — a name→Tool map, the single surface the model's tool calls dispatch
// against. Built-in tools (s06) and MCP-discovered tools (this chapter) both land
// here; MergeMCPTools is what folds a remote server's tools/list into it. This is
// the Go analogue of how continue collects local tools and MCP server tools into
// one list before handing the schemas to the model.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register adds (or replaces) a tool under its advertised name.
func (r *Registry) Register(t Tool) {
	r.tools[t.Schema().Name] = t
}

// Get looks up a tool by name; ok is false when it is not registered.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Len reports how many tools are registered.
func (r *Registry) Len() int { return len(r.tools) }

// Schemas returns every registered tool's schema, sorted by name so the order is
// deterministic across runs (Go map iteration is randomized). A real chat loop
// passes this slice to StreamChat so the model knows the full tool surface.
func (r *Registry) Schemas() []ToolSchema {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sortStrings(names)
	out := make([]ToolSchema, 0, len(names))
	for _, name := range names {
		out = append(out, r.tools[name].Schema())
	}
	return out
}

// sortStrings is a tiny insertion sort — kept local so provider.go needs no
// imports beyond context, matching the other sessions' minimal-dependency style.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}
