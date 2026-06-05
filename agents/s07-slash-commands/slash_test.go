package main

import (
	"context"
	"strings"
	"testing"
)

// collect drains a chunk channel into a single string, failing on an error
// chunk so tests can assert on composed prompts / streamed replies uniformly.
func collect(t *testing.T, ch <-chan StreamChunk) string {
	t.Helper()
	var b strings.Builder
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("stream error chunk: %v", chunk.Err)
		}
		b.WriteString(chunk.Text)
	}
	return b.String()
}

// Test 1 — the parser splits "/name args" into a name and its input, and leaves
// non-slash lines alone (ok=false) so they fall through to free chat.
func TestParseSlash(t *testing.T) {
	cases := []struct {
		line      string
		wantName  string
		wantInput string
		wantOK    bool
	}{
		{"/edit make it faster", "edit", "make it faster", true},
		{"/help", "help", "", true},
		{"  /commit  squash  ", "commit", "squash", true}, // leading space + trim
		{"just chatting", "", "just chatting", false},      // not a command
		{"email a@b.com", "", "email a@b.com", false},      // mid-line @ is not a slash
		{"/", "", "/", false},                              // a bare slash is not a command
	}
	for _, c := range cases {
		name, input, ok := ParseSlash(c.line)
		if ok != c.wantOK {
			t.Errorf("%q: ok = %v, want %v", c.line, ok, c.wantOK)
			continue
		}
		if ok {
			if name != c.wantName {
				t.Errorf("%q: name = %q, want %q", c.line, name, c.wantName)
			}
			if input != c.wantInput {
				t.Errorf("%q: input = %q, want %q", c.line, input, c.wantInput)
			}
		} else if input != c.wantInput {
			// On the non-slash path the original line is returned as input.
			t.Errorf("%q: passthrough input = %q, want %q", c.line, input, c.wantInput)
		}
	}
}

// Test 2 — Dispatch resolves a "/name" line to the registered command and runs
// it, threading the args through as Input.
func TestDispatchToCommand(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(EditCommand{}); err != nil {
		t.Fatal(err)
	}

	ch, isSlash, err := reg.Dispatch(context.Background(), "/edit add a doc comment", CommandContext{})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !isSlash {
		t.Fatal("expected /edit to be recognized as a slash command")
	}
	out := collect(t, ch)
	if !strings.Contains(out, "add a doc comment") {
		t.Errorf("dispatched output missing the instruction: %q", out)
	}

	// A non-slash line reports ok=false with a nil channel — the caller then
	// streams it as ordinary chat.
	ch, isSlash, err = reg.Dispatch(context.Background(), "hello there", CommandContext{})
	if err != nil {
		t.Fatalf("Dispatch(non-slash): %v", err)
	}
	if isSlash || ch != nil {
		t.Errorf("non-slash line: isSlash=%v ch=%v, want false/nil", isSlash, ch)
	}
}

// Test 3 — an unknown "/name" is a clean error (not a panic), and Dispatch
// still reports isSlash=true so the caller knows it was command-shaped.
func TestUnknownCommandError(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(EditCommand{}); err != nil {
		t.Fatal(err)
	}

	_, isSlash, err := reg.Dispatch(context.Background(), "/nope do something", CommandContext{})
	if err == nil {
		t.Fatal("expected error for unknown command, got nil")
	}
	if !isSlash {
		t.Error("unknown command is still slash-shaped; want isSlash=true")
	}
	if !strings.Contains(err.Error(), "nope") {
		t.Errorf("error should name the bad command: %v", err)
	}
}

// Test 4 — /edit composes the expected prompt: context blocks first, then the
// instruction frame wrapping the user's request.
func TestEditComposesPrompt(t *testing.T) {
	cctx := CommandContext{
		ContextItems: []ContextItem{{
			Name:        "calc.go",
			Description: "the file",
			Content:     "func add(a, b int) int { return a + b }",
		}},
	}
	ch, err := EditCommand{}.Run(context.Background(), "make add variadic", cctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := collect(t, ch)

	// The context item must appear before the instruction.
	ctxIdx := strings.Index(out, "func add(a, b int)")
	insIdx := strings.Index(out, "make add variadic")
	if ctxIdx < 0 || insIdx < 0 {
		t.Fatalf("composed prompt missing parts: %q", out)
	}
	if ctxIdx > insIdx {
		t.Errorf("context block should precede the instruction:\n%s", out)
	}
	if !strings.Contains(out, "reply with only the new code") {
		t.Errorf("missing the edit instruction frame: %q", out)
	}

	// Empty input is a clean error, not a panic.
	if _, err := (EditCommand{}).Run(context.Background(), "   ", cctx); err == nil {
		t.Error("expected error for empty /edit input, got nil")
	}
}

// Test 5 — /help lists every registered command, one line each.
func TestHelpListsCommands(t *testing.T) {
	reg := NewRegistry()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(reg.Register(EditCommand{}))
	must(reg.Register(CommitCommand{}))
	help := NewHelpCommand(reg)
	must(reg.Register(help))

	ch, err := help.Run(context.Background(), "", CommandContext{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := collect(t, ch)
	for _, want := range []string{"/edit", "/commit", "/help"} {
		if !strings.Contains(out, want) {
			t.Errorf("/help output missing %q:\n%s", want, out)
		}
	}
}

// Test 6 — a duplicate Register is rejected, and Register tolerates a leading
// slash in the command name.
func TestRegistryDuplicateAndSlashTolerant(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(EditCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(EditCommand{}); err == nil {
		t.Error("expected error registering /edit twice, got nil")
	}

	// A custom command named "/summarize" registers and resolves as "summarize".
	custom := convertCustomCommand(SlashCommand{
		Name:   "/summarize",
		Prompt: "Summarize:\n{{input}}",
	}, nil)
	if err := reg.Register(custom); err != nil {
		t.Fatalf("register custom: %v", err)
	}
	if _, ok := reg.Resolve("summarize"); !ok {
		t.Error("custom command should resolve without the leading slash")
	}
}

// Test 7 — a custom (YAML-style) command interpolates {{input}} + {{context}}
// into its prompt template, the convertCustomCommandToSlashCommand path.
func TestCustomTemplateInterpolates(t *testing.T) {
	cmd := convertCustomCommand(SlashCommand{
		Name:        "review",
		Description: "review code",
		Prompt:      "Review this {{context}}\n\nFocus on: {{input}}",
	}, nil) // nil LLM → compose-only, returns the rendered prompt

	cctx := CommandContext{ContextItems: []ContextItem{{
		Name: "x.go", Description: "src", Content: "var x = 1",
	}}}
	ch, err := cmd.Run(context.Background(), "naming", cctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := collect(t, ch)
	if !strings.Contains(out, "var x = 1") {
		t.Errorf("{{context}} not interpolated: %q", out)
	}
	if !strings.Contains(out, "Focus on: naming") {
		t.Errorf("{{input}} not interpolated: %q", out)
	}
}

// Test 8 — /commit composes a prompt AND streams it through the LLM, proving the
// "compose and call" path (vs /edit's "compose only").
func TestCommitStreamsThroughLLM(t *testing.T) {
	llm := &FakeProvider{Reply: "fix: handle nil input"}
	ch, err := CommitCommand{}.Run(context.Background(), "", CommandContext{
		LLM: llm,
		ContextItems: []ContextItem{{
			Name: "diff", Description: "changes", Content: "+ if x == nil { return }",
		}},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := collect(t, ch)
	if out != "fix: handle nil input" {
		t.Errorf("streamed reply = %q, want %q", out, "fix: handle nil input")
	}

	// A nil LLM is a clean error, not a panic.
	if _, err := (CommitCommand{}).Run(context.Background(), "", CommandContext{}); err == nil {
		t.Error("expected error when /commit has no LLM, got nil")
	}
}
