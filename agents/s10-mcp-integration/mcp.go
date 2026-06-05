package main

// mcp.go — a minimal Model Context Protocol (MCP) client over JSON-RPC 2.0.
//
// MCP is "USB-C for LLM tools": a server exposes tools (and prompts/resources)
// behind one protocol, and any compliant client can discover and call them. The
// client side, stripped to its spine, is exactly three request/response round
// trips:
//
//	initialize  → server announces protocolVersion + capabilities (handshake)
//	tools/list  → server returns its tools as JSON {name, description, inputSchema}
//	tools/call  → client invokes one tool by name with arguments; server runs it
//
// Every message rides JSON-RPC 2.0: a request carries {jsonrpc:"2.0", id, method,
// params}; the matching response carries {jsonrpc:"2.0", id, result} on success
// or {jsonrpc:"2.0", id, error:{code,message}} on failure. We model the wire
// shape exactly, then hide the transport behind a one-method interface so the
// same client drives a real stdio/HTTP server upstream OR the in-process fake
// server we use for hermetic tests.
//
// Upstream this whole flow lives in core/context/mcp/MCPConnection.ts: the SDK
// Client connects a transport, then calls client.listTools / client.callTool.
// We collapse the SDK + transports into ~one Transport interface and ~one
// McpClient, keeping the request → response → map-into-ToolSchema shape.

import (
	"context"
	"encoding/json"
	"fmt"
)

// jsonRPCVersion is the only protocol version string JSON-RPC 2.0 permits in the
// "jsonrpc" field. Both requests and responses must carry it verbatim.
const jsonRPCVersion = "2.0"

// mcpProtocolVersion is the MCP protocol revision the client advertises in the
// initialize handshake. A real server checks this for compatibility; our fake
// echoes it back.
const mcpProtocolVersion = "2024-11-05"

// ---------------------------------------------------------------------------
// JSON-RPC 2.0 wire types
// ---------------------------------------------------------------------------

// JSONRPCRequest is one call from client to server. ID correlates the response
// (JSON-RPC allows out-of-order replies, so the id, not arrival order, is the
// link). Params is left as a raw map because each method has its own shape;
// keeping it generic means one request type serves initialize, tools/list, and
// tools/call alike.
type JSONRPCRequest struct {
	JSONRPC string                 `json:"jsonrpc"`          // always "2.0"
	ID      int                    `json:"id"`               // correlates the response
	Method  string                 `json:"method"`           // "initialize" | "tools/list" | "tools/call"
	Params  map[string]interface{} `json:"params,omitempty"` // method-specific arguments
}

// JSONRPCResponse is the server's reply. Exactly one of Result / Error is set:
// Result holds the method payload on success; Error describes a failure. Result
// is json.RawMessage so the caller decodes it into the right per-method struct
// only after confirming Error is nil — we never half-parse a failed response.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// ---------------------------------------------------------------------------
// MCP method payloads (the bodies inside Result)
// ---------------------------------------------------------------------------

// InitializeResult is what `initialize` returns: the server's negotiated
// protocol version and a free-form capabilities object (we keep it generic
// because we only assert the handshake succeeded, not the exact capabilities).
type InitializeResult struct {
	ProtocolVersion string                 `json:"protocolVersion"`
	Capabilities    map[string]interface{} `json:"capabilities"`
	ServerInfo      struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

// mcpToolDef is one entry in a tools/list result, in MCP's own JSON shape. Note
// the key is "inputSchema" (MCP) — ListTools maps this into our ToolSchema whose
// JSON key is "input_schema" (Anthropic). That rename is the small but real
// translation between the MCP wire and the model-facing schema.
type mcpToolDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
}

// listToolsResult wraps the tools array tools/list returns.
type listToolsResult struct {
	Tools []mcpToolDef `json:"tools"`
}

// mcpContent is one item in a tools/call result's content array. MCP supports
// several types (text, resource, image); we handle "text" — the common case —
// and surface any other type as an explanatory note rather than dropping it.
type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// callToolResult is the body of a tools/call response: a content array plus an
// isError flag. isError lets a server report a *tool-level* failure (e.g. "file
// not found") inside an otherwise-successful JSON-RPC response — distinct from a
// JSON-RPC protocol error. CallTool checks it and turns true into a Go error.
type callToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError"`
}

// ---------------------------------------------------------------------------
// Transport — the seam between the client and any server
// ---------------------------------------------------------------------------

// Transport carries one JSON-RPC request to a server and returns its response.
// This single method is the entire abstraction over "how do bytes reach the
// server": upstream it is stdio / SSE / HTTP / websocket; here the only
// implementation is inProcTransport (fakeserver.go), a direct in-process call.
// Because McpClient depends on this interface and nothing else, the client is
// fully testable with no network, no subprocess, no sockets.
type Transport interface {
	Send(ctx context.Context, req JSONRPCRequest) (JSONRPCResponse, error)
}

// ---------------------------------------------------------------------------
// McpClient — initialize / tools/list / tools/call
// ---------------------------------------------------------------------------

// McpClient is a connection to one MCP server. It owns the transport and a
// monotonic request-id counter so every call gets a fresh, correlatable id.
// serverID names the server (used when building ContextItems and, in a fuller
// system, when routing mcp://<id>/<tool> URIs back to the right connection).
type McpClient struct {
	serverID  string
	transport Transport
	nextID    int
}

// NewMcpClient wires a client to a transport. serverID is a human label for the
// server (e.g. "demo-fs").
func NewMcpClient(serverID string, t Transport) *McpClient {
	return &McpClient{serverID: serverID, transport: t}
}

// call is the one place a JSON-RPC round trip happens: it stamps the next id,
// sends the request, and validates the envelope (matching id, no error) before
// handing the raw Result back to the typed wrappers below. Centralizing it means
// id management and error-vs-result discrimination are written once, not per
// method.
func (c *McpClient) call(ctx context.Context, method string, params map[string]interface{}) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID

	resp, err := c.transport.Send(ctx, JSONRPCRequest{
		JSONRPC: jsonRPCVersion,
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp %q transport error: %w", method, err)
	}
	// A JSON-RPC error object is a real failure — surface code + message.
	if resp.Error != nil {
		return nil, fmt.Errorf("mcp %q rpc error %d: %s", method, resp.Error.Code, resp.Error.Message)
	}
	// The id must match what we sent; a mismatch means the transport crossed
	// wires and we must not trust the payload.
	if resp.ID != id {
		return nil, fmt.Errorf("mcp %q id mismatch: sent %d got %d", method, id, resp.ID)
	}
	return resp.Result, nil
}

// Initialize performs the MCP handshake. It is the first call on any connection:
// the client states its protocol version + capabilities, the server replies with
// the version it agrees to speak. We do not gate later calls on the result here
// (the fake always agrees), but returning it lets a caller log or assert the
// negotiated version — exactly what MCPConnection.connectClient does before it
// lists tools.
func (c *McpClient) Initialize(ctx context.Context) (InitializeResult, error) {
	raw, err := c.call(ctx, "initialize", map[string]interface{}{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]interface{}{},
		"clientInfo": map[string]interface{}{
			"name":    "learn-continue-client",
			"version": "1.0.0",
		},
	})
	if err != nil {
		return InitializeResult{}, err
	}
	var out InitializeResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return InitializeResult{}, fmt.Errorf("mcp initialize: bad result: %w", err)
	}
	return out, nil
}

// ListTools asks the server for its tools and maps each one into a ToolSchema —
// the model-facing shape. This mapping is the heart of the chapter: after it
// runs, a remote tool looks exactly like a local one to the registry and the
// model. The MCP "inputSchema" key becomes our ToolSchema.InputSchema (whose
// JSON tag is "input_schema"); name and description pass through unchanged.
func (c *McpClient) ListTools(ctx context.Context) ([]ToolSchema, error) {
	raw, err := c.call(ctx, "tools/list", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	var res listToolsResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcp tools/list: bad result: %w", err)
	}
	out := make([]ToolSchema, 0, len(res.Tools))
	for _, t := range res.Tools {
		out = append(out, ToolSchema{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.InputSchema, // MCP "inputSchema" → our "input_schema"
		})
	}
	return out, nil
}

// CallTool invokes one tool on the server by name with the model's arguments and
// returns its output as ContextItems. Two failure modes are kept distinct: a
// JSON-RPC error (handled in call) means the *call* failed; an isError:true
// result means the *tool* failed but the call succeeded — we convert that into a
// Go error carrying the server's message so the agent loop can feed "the tool
// failed because X" back to the model. Each "text" content item becomes one
// ContextItem; an unknown content type is surfaced as a note, never silently
// dropped. Mirrors callTool.ts callToolFromUri (L98-181).
func (c *McpClient) CallTool(ctx context.Context, name string, args map[string]interface{}) ([]ContextItem, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]interface{}{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return nil, err
	}
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcp tools/call %q: bad result: %w", name, err)
	}
	if res.IsError {
		// The server ran the tool and it reported failure; bubble the text up.
		return nil, fmt.Errorf("mcp tool %q failed: %s", name, joinTextContent(res.Content))
	}
	items := make([]ContextItem, 0, len(res.Content))
	for _, ct := range res.Content {
		switch ct.Type {
		case "text":
			items = append(items, ContextItem{
				Name:        c.serverID + "/" + name,
				Description: "MCP tool output",
				Content:     ct.Text,
			})
		default:
			items = append(items, ContextItem{
				Name:        c.serverID + "/" + name,
				Description: "MCP item (unsupported type)",
				Content:     fmt.Sprintf("[unsupported content type %q]", ct.Type),
			})
		}
	}
	return items, nil
}

// joinTextContent concatenates the text of every content item, for error
// messages where we want the server's explanation in one string.
func joinTextContent(content []mcpContent) string {
	s := ""
	for i, c := range content {
		if i > 0 {
			s += "; "
		}
		s += c.Text
	}
	return s
}

// ---------------------------------------------------------------------------
// mcpTool — making a remote tool satisfy the local Tool interface
// ---------------------------------------------------------------------------

// mcpTool adapts one server-side tool to the local Tool interface. It holds the
// schema discovered via ListTools plus the client to route Call through. This is
// the polymorphism payoff: the dispatcher calls Tool.Call, and whether that runs
// local Go code (s06) or a JSON-RPC round trip (here) is invisible above this
// type. Upstream the analogue is how an mcp:// tool is dispatched through
// callToolFromUri to the owning MCPConnection.
type mcpTool struct {
	schema ToolSchema
	client *McpClient
}

func (t *mcpTool) Schema() ToolSchema { return t.schema }

func (t *mcpTool) Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error) {
	return t.client.CallTool(ctx, t.schema.Name, input)
}

// MergeMCPTools performs the discover-and-merge step end to end: handshake, list
// the server's tools, wrap each as an mcpTool, and register it. After this the
// registry holds remote tools alongside whatever local built-ins were added
// before — one surface for the model. It returns the count merged so callers can
// report "discovered N tools". This is the s10 verb: continue connecting to an
// MCP server and folding its tools into the local registry.
func MergeMCPTools(ctx context.Context, reg *Registry, client *McpClient) (int, error) {
	if _, err := client.Initialize(ctx); err != nil {
		return 0, err
	}
	schemas, err := client.ListTools(ctx)
	if err != nil {
		return 0, err
	}
	for _, s := range schemas {
		reg.Register(&mcpTool{schema: s, client: client})
	}
	return len(schemas), nil
}
