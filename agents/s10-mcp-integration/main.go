package main

// main.go — a runnable demo of the s10 MCP flow, end to end, fully offline.
//
// It mirrors what continue does on startup, minus the network: stand up an MCP
// server, connect a client, discover the server's tools, fold them into the
// local tool registry, then exercise a couple by routing calls back over
// JSON-RPC. The fake server lives in-process, so `go run .` needs no API key, no
// subprocess, and no sockets — the output below is reproducible.
//
//	$ go run .

import (
	"context"
	"fmt"
	"os"
)

func main() {
	ctx := context.Background()

	// 1. Stand up the (in-process) MCP server and a transport to reach it.
	//    Upstream this is a child process or HTTP endpoint; here it is a struct.
	server := NewFakeMCPServer()
	transport := NewInProcTransport(server)
	client := NewMcpClient("demo-fs", transport)

	// 2. A registry that, in a fuller agent, already holds local built-in tools
	//    (s06). MergeMCPTools will add the remote ones beside them.
	reg := NewRegistry()

	// 3. Discover + merge: initialize handshake → tools/list → register each
	//    discovered tool as a local-looking Tool. This is the s10 verb.
	n, err := MergeMCPTools(ctx, reg, client)
	if err != nil {
		fmt.Fprintln(os.Stderr, "merge mcp tools:", err)
		os.Exit(1)
	}
	fmt.Printf("connected to MCP server %q, discovered %d tools\n", "demo-fs", n)

	// 4. Show the merged tool surface the model would see (sorted, deterministic).
	fmt.Println("registry now exposes:")
	for _, sch := range reg.Schemas() {
		fmt.Printf("  - %s: %s\n", sch.Name, sch.Description)
	}

	// 5. Route a call to the "echo" tool through the registry. The dispatcher
	//    does not know (or care) that this is a remote tool — Tool.Call forwards
	//    it over JSON-RPC to the server.
	if err := runTool(ctx, reg, "echo", map[string]interface{}{
		"text": "hello from MCP over JSON-RPC",
	}); err != nil {
		fmt.Fprintln(os.Stderr, "call echo:", err)
		os.Exit(1)
	}

	// 6. And the "add" tool, to show structured arguments flowing across.
	if err := runTool(ctx, reg, "add", map[string]interface{}{
		"a": 2.0,
		"b": 3.0,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "call add:", err)
		os.Exit(1)
	}
}

// runTool looks a tool up in the registry by name and calls it, printing each
// ContextItem it returns. This is the slice of the agent loop that dispatches a
// model-issued tool_use — identical whether the tool is local or MCP-backed.
func runTool(ctx context.Context, reg *Registry, name string, args map[string]interface{}) error {
	tool, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("tool %q not in registry", name)
	}
	items, err := tool.Call(ctx, args)
	if err != nil {
		return err
	}
	fmt.Printf("call %q -> ", name)
	for i, it := range items {
		if i > 0 {
			fmt.Print(" | ")
		}
		fmt.Printf("%s", it.Content)
	}
	fmt.Println()
	return nil
}
