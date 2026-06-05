package main

// fakeserver.go — an in-process MCP server, so the whole client↔server protocol
// runs inside one Go process with no subprocess, socket, or network. This is the
// hermetic-test transport: upstream a server is a separate program reached over
// stdio/HTTP (MCPConnection.constructStdioTransport), here it is a struct whose
// Handle method we call directly.
//
// The fake serves two tools — "echo" (returns its text) and "add" (sums two
// numbers) — and follows JSON-RPC 2.0 to the letter: it dispatches on Method,
// returns a result for known methods, and returns the standard -32601
// "Method not found" / -32700 "Parse error" objects otherwise. That fidelity is
// what lets the client's error paths be tested against a *real* protocol error
// rather than a Go panic.

import (
	"context"
	"encoding/json"
	"fmt"
)

// JSON-RPC 2.0 standard error codes (subset). We use the two the protocol layer
// can actually produce: a request that does not decode (Parse error) and a
// method the server does not implement (Method not found).
const (
	codeParseError     = -32700
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// FakeMCPServer is a minimal MCP server. It is stateless apart from the static
// tool catalog, which keeps the demo and tests deterministic.
type FakeMCPServer struct{}

// NewFakeMCPServer returns a ready server.
func NewFakeMCPServer() *FakeMCPServer { return &FakeMCPServer{} }

// catalog is the tool set this server advertises via tools/list. Each entry's
// InputSchema is a real JSON-Schema fragment, exactly what a model needs to
// produce valid arguments.
func (s *FakeMCPServer) catalog() []mcpToolDef {
	return []mcpToolDef{
		{
			Name:        "echo",
			Description: "Echo the provided text back to the caller.",
			InputSchema: map[string]interface{}{
				"type":     "object",
				"required": []interface{}{"text"},
				"properties": map[string]interface{}{
					"text": map[string]interface{}{"type": "string"},
				},
			},
		},
		{
			Name:        "add",
			Description: "Add two numbers and return the sum.",
			InputSchema: map[string]interface{}{
				"type":     "object",
				"required": []interface{}{"a", "b"},
				"properties": map[string]interface{}{
					"a": map[string]interface{}{"type": "number"},
					"b": map[string]interface{}{"type": "number"},
				},
			},
		},
	}
}

// Handle is the server's dispatch loop: one JSON-RPC request in, one response
// out. It mirrors a real server's switch on the method name. Every branch
// returns a response carrying the *same id* as the request (the correlation
// contract) and sets exactly one of Result / Error.
func (s *FakeMCPServer) Handle(req JSONRPCRequest) JSONRPCResponse {
	switch req.Method {
	case "initialize":
		return s.ok(req.ID, InitializeResult{
			ProtocolVersion: mcpProtocolVersion,
			Capabilities:    map[string]interface{}{"tools": map[string]interface{}{}},
			ServerInfo: struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			}{Name: "fake-mcp-server", Version: "0.1.0"},
		})

	case "tools/list":
		return s.ok(req.ID, listToolsResult{Tools: s.catalog()})

	case "tools/call":
		return s.handleCall(req)

	default:
		// Unknown method → the JSON-RPC standard -32601 error. The client turns
		// this into a Go error; this is the "unknown method" test path.
		return s.fail(req.ID, codeMethodNotFound, fmt.Sprintf("Method not found: %s", req.Method))
	}
}

// handleCall runs one tool. It reads name + arguments out of params, executes
// the named tool, and wraps the output as a callToolResult. A genuinely missing
// tool is an invalid-params error; a tool that runs but fails (e.g. add with a
// non-number) is reported via isError:true inside a successful response — the two
// distinct failure channels the client knows how to tell apart.
func (s *FakeMCPServer) handleCall(req JSONRPCRequest) JSONRPCResponse {
	name, _ := req.Params["name"].(string)
	args, _ := req.Params["arguments"].(map[string]interface{})
	if args == nil {
		args = map[string]interface{}{}
	}

	switch name {
	case "echo":
		text, _ := args["text"].(string)
		return s.ok(req.ID, callToolResult{
			Content: []mcpContent{{Type: "text", Text: text}},
		})

	case "add":
		a, aok := toFloat(args["a"])
		b, bok := toFloat(args["b"])
		if !aok || !bok {
			// Tool-level failure: the call succeeded, the tool could not run.
			return s.ok(req.ID, callToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "add requires numeric 'a' and 'b'"}},
			})
		}
		return s.ok(req.ID, callToolResult{
			Content: []mcpContent{{Type: "text", Text: formatNumber(a + b)}},
		})

	default:
		return s.fail(req.ID, codeInvalidParams, fmt.Sprintf("Unknown tool: %s", name))
	}
}

// ok builds a success response, marshalling the payload into Result. If marshal
// somehow fails we degrade to an internal error rather than returning a malformed
// envelope.
func (s *FakeMCPServer) ok(id int, payload interface{}) JSONRPCResponse {
	raw, err := json.Marshal(payload)
	if err != nil {
		return s.fail(id, codeParseError, "server failed to marshal result")
	}
	return JSONRPCResponse{JSONRPC: jsonRPCVersion, ID: id, Result: raw}
}

// fail builds a JSON-RPC error response.
func (s *FakeMCPServer) fail(id, code int, msg string) JSONRPCResponse {
	return JSONRPCResponse{
		JSONRPC: jsonRPCVersion,
		ID:      id,
		Error:   &JSONRPCError{Code: code, Message: msg},
	}
}

// ---------------------------------------------------------------------------
// inProcTransport — the in-process wire
// ---------------------------------------------------------------------------

// inProcTransport is the Transport implementation that connects an McpClient to a
// FakeMCPServer with no I/O. Crucially it still *serializes* the request to JSON
// and deserializes it back before handing it to the server — so the bytes take
// the same round trip a real transport would, and a request that cannot be
// encoded/decoded produces a genuine -32700 Parse error. That is what makes the
// "malformed request" test meaningful rather than a no-op.
type inProcTransport struct {
	server *FakeMCPServer
}

// NewInProcTransport pairs a transport with a server.
func NewInProcTransport(server *FakeMCPServer) *inProcTransport {
	return &inProcTransport{server: server}
}

// Send marshals the request to JSON, decodes it back into a request struct
// (this is where a malformed request is caught), dispatches it to the server,
// and round-trips the response through JSON too. ctx cancellation is honored
// before dispatch so an abandoned call returns promptly.
func (t *inProcTransport) Send(ctx context.Context, req JSONRPCRequest) (JSONRPCResponse, error) {
	if err := ctx.Err(); err != nil {
		return JSONRPCResponse{}, err
	}

	// Serialize → deserialize: the same path real bytes travel.
	wire, err := json.Marshal(req)
	if err != nil {
		return JSONRPCResponse{}, fmt.Errorf("encode request: %w", err)
	}
	var decoded JSONRPCRequest
	if err := json.Unmarshal(wire, &decoded); err != nil {
		// A request that does not parse never reaches the dispatch switch; the
		// server answers with the standard Parse-error object.
		return t.server.fail(req.ID, codeParseError, "Parse error"), nil
	}

	resp := t.server.Handle(decoded)

	// Round-trip the response too, so the client decodes exactly what a real
	// server would have put on the wire.
	rwire, err := json.Marshal(resp)
	if err != nil {
		return JSONRPCResponse{}, fmt.Errorf("encode response: %w", err)
	}
	var rdecoded JSONRPCResponse
	if err := json.Unmarshal(rwire, &rdecoded); err != nil {
		return JSONRPCResponse{}, fmt.Errorf("decode response: %w", err)
	}
	return rdecoded, nil
}

// ---------------------------------------------------------------------------
// small numeric helpers (kept local; stdlib-only)
// ---------------------------------------------------------------------------

// toFloat coerces a JSON-decoded value (float64, or a numeric string) to a
// float64. JSON numbers decode to float64 in Go, so that is the common path; we
// also accept an int in case a caller hands one in directly.
func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	default:
		return 0, false
	}
}

// formatNumber prints a float without a trailing ".0" when it is integral, so
// add(2,3) reads as "5", not "5.000000".
func formatNumber(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%g", f)
}
