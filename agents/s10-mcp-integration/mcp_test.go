package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// newTestClient wires a client to the in-process fake server — the standard
// hermetic setup every test uses.
func newTestClient() *McpClient {
	return NewMcpClient("test", NewInProcTransport(NewFakeMCPServer()))
}

// Test 1: the initialize handshake succeeds and the server agrees on the
// protocol version the client advertised.
func TestInitializeHandshake(t *testing.T) {
	c := newTestClient()
	res, err := c.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if res.ProtocolVersion != mcpProtocolVersion {
		t.Errorf("protocolVersion = %q, want %q", res.ProtocolVersion, mcpProtocolVersion)
	}
	if res.ServerInfo.Name == "" {
		t.Errorf("expected non-empty serverInfo.name")
	}
}

// Test 2: tools/list returns the server's tools mapped into ToolSchema, with the
// MCP "inputSchema" carried into our InputSchema (the wire→model rename).
func TestListToolsMappedToToolSchema(t *testing.T) {
	c := newTestClient()
	schemas, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(schemas) != 2 {
		t.Fatalf("got %d tools, want 2", len(schemas))
	}

	byName := map[string]ToolSchema{}
	for _, s := range schemas {
		byName[s.Name] = s
	}
	echo, ok := byName["echo"]
	if !ok {
		t.Fatalf("echo tool missing from %v", byName)
	}
	if echo.Description == "" {
		t.Errorf("echo description should pass through, got empty")
	}
	// The inputSchema must have survived the MCP→ToolSchema mapping.
	if echo.InputSchema == nil {
		t.Fatalf("echo.InputSchema is nil; mapping dropped inputSchema")
	}
	if echo.InputSchema["type"] != "object" {
		t.Errorf("echo.InputSchema[type] = %v, want object", echo.InputSchema["type"])
	}
	if _, ok := byName["add"]; !ok {
		t.Errorf("add tool missing from %v", byName)
	}
}

// Test 3: tools/call routes to the server and returns the tool's result as
// ContextItems.
func TestCallToolReturnsResult(t *testing.T) {
	c := newTestClient()
	items, err := c.CallTool(context.Background(), "echo", map[string]interface{}{
		"text": "ping",
	})
	if err != nil {
		t.Fatalf("CallTool echo: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	if items[0].Content != "ping" {
		t.Errorf("echo content = %q, want %q", items[0].Content, "ping")
	}

	// "add" exercises structured numeric args round-tripping through JSON.
	sum, err := c.CallTool(context.Background(), "add", map[string]interface{}{
		"a": 2.0, "b": 40.0,
	})
	if err != nil {
		t.Fatalf("CallTool add: %v", err)
	}
	if sum[0].Content != "42" {
		t.Errorf("add content = %q, want %q", sum[0].Content, "42")
	}
}

// Test 4: an unknown JSON-RPC method comes back as a -32601 error, surfaced as a
// Go error rather than a panic or a silently-empty result.
func TestUnknownMethodError(t *testing.T) {
	c := newTestClient()
	// call is unexported but in-package; reach the error path directly.
	_, err := c.call(context.Background(), "tools/nonexistent", map[string]interface{}{})
	if err == nil {
		t.Fatal("expected error for unknown method, got nil")
	}
	if !strings.Contains(err.Error(), "Method not found") {
		t.Errorf("error = %q, want it to mention 'Method not found'", err.Error())
	}
}

// Test 5: a malformed request (a param value that cannot be JSON-encoded) is
// caught by the transport's serialize step and reported, never panicking.
func TestMalformedRequestError(t *testing.T) {
	transport := NewInProcTransport(NewFakeMCPServer())
	// A channel cannot be marshalled to JSON → encode fails inside Send.
	_, err := transport.Send(context.Background(), JSONRPCRequest{
		JSONRPC: jsonRPCVersion,
		ID:      1,
		Method:  "tools/call",
		Params:  map[string]interface{}{"arguments": make(chan int)},
	})
	if err == nil {
		t.Fatal("expected encode error for unmarshalable params, got nil")
	}
	if !strings.Contains(err.Error(), "encode request") {
		t.Errorf("error = %q, want it to mention 'encode request'", err.Error())
	}
}

// Test 6: a tool that runs but reports failure (isError:true) becomes a Go error
// carrying the server's message — distinct from a protocol error.
func TestToolLevelErrorBecomesGoError(t *testing.T) {
	c := newTestClient()
	_, err := c.CallTool(context.Background(), "add", map[string]interface{}{
		"a": "not-a-number", "b": 3.0,
	})
	if err == nil {
		t.Fatal("expected tool-level error, got nil")
	}
	if !strings.Contains(err.Error(), "requires numeric") {
		t.Errorf("error = %q, want it to carry the tool's message", err.Error())
	}
}

// Test 7: MergeMCPTools performs the whole discover-and-merge and the registry
// then exposes the remote tools as ordinary Tools that route over JSON-RPC.
func TestMergeMCPToolsIntoRegistry(t *testing.T) {
	reg := NewRegistry()
	c := newTestClient()
	n, err := MergeMCPTools(context.Background(), reg, c)
	if err != nil {
		t.Fatalf("MergeMCPTools: %v", err)
	}
	if n != 2 || reg.Len() != 2 {
		t.Fatalf("merged=%d reg.Len=%d, want 2 and 2", n, reg.Len())
	}
	tool, ok := reg.Get("echo")
	if !ok {
		t.Fatal("echo not registered after merge")
	}
	// The registered tool is remote, but calling it is indistinguishable from
	// a local tool: dispatch through the Tool interface.
	items, err := tool.Call(context.Background(), map[string]interface{}{"text": "via registry"})
	if err != nil {
		t.Fatalf("registry echo call: %v", err)
	}
	if items[0].Content != "via registry" {
		t.Errorf("content = %q, want %q", items[0].Content, "via registry")
	}
}

// Test 8: a cancelled context is honored by the transport before dispatch.
func TestContextCancellationHonored(t *testing.T) {
	c := newTestClient()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before the call
	_, err := c.ListTools(ctx)
	if err == nil {
		t.Fatal("expected error from cancelled context, got nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want it to wrap context.Canceled", err)
	}
}
