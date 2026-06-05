package main

// calltool_test.go — exercises the dispatcher and its failure modes. Every test
// uses t.TempDir() so the file/dir tools run against a real, isolated workspace
// with no network and no shared state. The five required behaviors:
//
//   1. dispatch + run    → callTool routes to a tool and returns its output
//   2. arg parse         → safeParseArgs handles good/blank/malformed JSON
//   3. unknown tool      → a hallucinated name is a graceful error, not a panic
//   4. missing arg       → a required field absent is a graceful error
//   5. result shape      → ToolResultBlock links the right tool_use id + body
//
// plus: a runtime tool error is caught, and the registry/schema plumbing works.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile is a small helper to seed a temp workspace.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
}

// (1) dispatch + run: a read_file call routes through the registry and returns
// the file's content as a ContextItem.
func TestCallTool_DispatchAndRun(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "hello.txt", "hello, tools")
	reg := DefaultRegistry(dir)

	res := callTool(context.Background(), reg, ToolCall{
		ID: "c1", Name: "read_file", Arguments: `{"filepath":"hello.txt"}`,
	})
	if res.ErrorMessage != "" {
		t.Fatalf("unexpected error: %s", res.ErrorMessage)
	}
	if len(res.ContextItems) != 1 {
		t.Fatalf("want 1 context item, got %d", len(res.ContextItems))
	}
	if got := res.ContextItems[0].Content; got != "hello, tools" {
		t.Fatalf("content = %q, want %q", got, "hello, tools")
	}
	if got := res.ContextItems[0].Name; got != "hello.txt" {
		t.Fatalf("name = %q, want %q", got, "hello.txt")
	}
}

// dispatch + run, write tool: run_terminal_command executes and returns stdout.
func TestCallTool_RunTerminalCommand(t *testing.T) {
	reg := DefaultRegistry(t.TempDir())
	res := callTool(context.Background(), reg, ToolCall{
		ID: "c2", Name: "run_terminal_command", Arguments: `{"command":"echo agentic"}`,
	})
	if res.ErrorMessage != "" {
		t.Fatalf("unexpected error: %s", res.ErrorMessage)
	}
	if got := res.ContextItems[0].Content; got != "agentic" {
		t.Fatalf("output = %q, want %q", got, "agentic")
	}
}

// dispatch + run, ls tool: lists directory entries, and optional dirPath defaults.
func TestCallTool_LSDispatch(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "a")
	writeFile(t, dir, "b.txt", "b")
	reg := DefaultRegistry(dir)

	res := callTool(context.Background(), reg, ToolCall{ID: "c3", Name: "ls", Arguments: `{}`})
	if res.ErrorMessage != "" {
		t.Fatalf("unexpected error: %s", res.ErrorMessage)
	}
	content := res.ContextItems[0].Content
	if !strings.Contains(content, "a.txt") || !strings.Contains(content, "b.txt") {
		t.Fatalf("listing missing entries: %q", content)
	}
}

// (2) arg parse: safeParseArgs is best-effort — good JSON parses, blank and
// malformed both yield an empty map (never a panic / error).
func TestSafeParseArgs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want map[string]interface{}
	}{
		{"object", `{"filepath":"x.go"}`, map[string]interface{}{"filepath": "x.go"}},
		{"blank", "   ", map[string]interface{}{}},
		{"empty_braces", `{}`, map[string]interface{}{}},
		{"malformed", `{filepath: x`, map[string]interface{}{}},
		{"json_null", `null`, map[string]interface{}{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := safeParseArgs(tc.raw)
			if len(got) != len(tc.want) {
				t.Fatalf("len = %d, want %d (%v)", len(got), len(tc.want), got)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Fatalf("key %q = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

// (3) unknown tool: a name not in the registry returns an error message, empty
// items, and crucially does not panic.
func TestCallTool_UnknownTool(t *testing.T) {
	reg := DefaultRegistry(t.TempDir())
	res := callTool(context.Background(), reg, ToolCall{ID: "c4", Name: "make_coffee", Arguments: `{}`})
	if res.ErrorMessage == "" {
		t.Fatal("expected an error message for an unknown tool")
	}
	if !strings.Contains(res.ErrorMessage, "make_coffee") {
		t.Fatalf("error should name the tool, got %q", res.ErrorMessage)
	}
	if len(res.ContextItems) != 0 {
		t.Fatalf("expected no context items on error, got %d", len(res.ContextItems))
	}
}

// (4) missing arg: read_file without its required "filepath" fails validation
// before the tool ever runs.
func TestCallTool_MissingRequiredArg(t *testing.T) {
	reg := DefaultRegistry(t.TempDir())
	res := callTool(context.Background(), reg, ToolCall{ID: "c5", Name: "read_file", Arguments: `{}`})
	if res.ErrorMessage == "" {
		t.Fatal("expected an error for a missing required argument")
	}
	if !strings.Contains(res.ErrorMessage, "filepath") {
		t.Fatalf("error should name the missing arg, got %q", res.ErrorMessage)
	}
}

// a runtime tool error (file does not exist) is caught and reported, not panicked.
func TestCallTool_RuntimeErrorIsCaught(t *testing.T) {
	reg := DefaultRegistry(t.TempDir())
	res := callTool(context.Background(), reg, ToolCall{
		ID: "c6", Name: "read_file", Arguments: `{"filepath":"nope.txt"}`,
	})
	if res.ErrorMessage == "" {
		t.Fatal("expected a runtime error message")
	}
	if len(res.ContextItems) != 0 {
		t.Fatalf("expected no items on runtime error, got %d", len(res.ContextItems))
	}
}

// (5) result shape: ToolResultBlock links the originating tool_use id and folds
// the body into the tool_result content (success path and error path).
func TestToolResultBlock_Shape(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "f.txt", "body text")
	reg := DefaultRegistry(dir)

	// success: content is the joined item bodies, linked to the call id.
	call := ToolCall{ID: "abc123", Name: "read_file", Arguments: `{"filepath":"f.txt"}`}
	block := ToolResultBlock(call, callTool(context.Background(), reg, call))
	if block.Type != "tool_result" {
		t.Fatalf("type = %q, want tool_result", block.Type)
	}
	if block.ToolUseID != "abc123" {
		t.Fatalf("tool_use_id = %q, want abc123", block.ToolUseID)
	}
	if body, _ := block.ToolContent.(string); body != "body text" {
		t.Fatalf("body = %q, want %q", body, "body text")
	}

	// error: the body is prefixed with "Error:" so the model can react to it.
	bad := ToolCall{ID: "err1", Name: "ghost", Arguments: `{}`}
	eb := ToolResultBlock(bad, callTool(context.Background(), reg, bad))
	if body, _ := eb.ToolContent.(string); !strings.HasPrefix(body, "Error:") {
		t.Fatalf("error body = %q, want Error: prefix", body)
	}
}

// registry plumbing: Get resolves and reports unknowns; Schemas is sorted and
// complete; Register can shadow a built-in by name.
func TestRegistry(t *testing.T) {
	reg := DefaultRegistry(t.TempDir())
	if _, ok := reg.Get("read_file"); !ok {
		t.Fatal("read_file should be registered")
	}
	if _, ok := reg.Get("nope"); ok {
		t.Fatal("nope should not be registered")
	}
	schemas := reg.Schemas()
	if len(schemas) != 3 {
		t.Fatalf("want 3 schemas, got %d", len(schemas))
	}
	// sorted by name: ls, read_file, run_terminal_command
	if schemas[0].Name != "ls" || schemas[2].Name != "run_terminal_command" {
		t.Fatalf("schemas not sorted: %v", []string{schemas[0].Name, schemas[1].Name, schemas[2].Name})
	}
}

// compile-time check: every built-in actually satisfies the Tool interface.
var (
	_ Tool = (*ReadFileTool)(nil)
	_ Tool = (*LSTool)(nil)
	_ Tool = (*RunTerminalCommandTool)(nil)
)
