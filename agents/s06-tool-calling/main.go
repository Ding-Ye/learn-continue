package main

// main.go — the CLI demo. It plays the role of the agent loop's tool-dispatch
// step without needing a live model: we hand-write the tool_use calls a model
// *would* emit, run them through callTool against a real registry, and print the
// tool_result each produced — including the error path.
//
//	usage: s06 [-root <dir>]
//
// Run it against a directory (defaults to a self-contained sample we create in a
// temp dir) to watch read_file / ls / run_terminal_command dispatch, and to see
// an unknown tool and a missing-argument call fail *gracefully* (an error
// tool_result, not a crash) — which is the whole point of the chapter.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	root := flag.String("root", "", "workspace root the tools resolve paths under (default: a temp sample dir)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"usage: s06 [-root <dir>]\n\n"+
				"  Dispatch a scripted sequence of tool_use calls through callTool\n"+
				"  against a real tool registry (read_file, ls, run_terminal_command),\n"+
				"  printing each tool_result. With no -root, a small sample directory\n"+
				"  is created in a temp dir so the demo is self-contained.\n")
	}
	flag.Parse()

	workspace := *root
	if workspace == "" {
		workspace = mustSampleDir()
		defer os.RemoveAll(workspace)
	}

	reg := DefaultRegistry(workspace)

	// Advertise what the model would see: the tool schemas the registry exposes.
	fmt.Println("== registered tools ==")
	for _, s := range reg.Schemas() {
		fmt.Printf("- %s: %s\n", s.Name, s.Description)
	}
	fmt.Println()

	// The scripted tool_use calls — exactly the ToolCalls a model emits. The last
	// two are deliberate failures to show graceful error handling.
	calls := []ToolCall{
		{ID: "call_1", Name: "ls", Arguments: `{}`},
		{ID: "call_2", Name: "read_file", Arguments: `{"filepath":"greeting.txt"}`},
		{ID: "call_3", Name: "run_terminal_command", Arguments: `{"command":"echo hello from the shell"}`},
		{ID: "call_4", Name: "make_coffee", Arguments: `{}`}, // unknown tool
		{ID: "call_5", Name: "read_file", Arguments: `{}`},   // missing required arg
	}

	fmt.Println("== dispatch ==")
	for _, call := range calls {
		result := callTool(context.Background(), reg, call)
		block := ToolResultBlock(call, result)
		status := "ok"
		if result.ErrorMessage != "" {
			status = "error"
		}
		fmt.Printf("[%s] %s -> %s\n", call.ID, call.Name, status)
		fmt.Printf("  tool_use_id=%s\n", block.ToolUseID)
		fmt.Printf("  %s\n", block.ToolContent)
	}
}

// mustSampleDir writes a tiny self-contained workspace to a temp dir so the demo
// runs anywhere with deterministic output.
func mustSampleDir() string {
	dir, err := os.MkdirTemp("", "s06-demo-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkdtemp:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(dir, "greeting.txt"), []byte("hello, tools"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write sample:", err)
		os.Exit(1)
	}
	return dir
}
