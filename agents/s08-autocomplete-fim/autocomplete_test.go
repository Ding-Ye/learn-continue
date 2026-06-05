package main

import (
	"context"
	"strings"
	"testing"
)

// (1) extractPrefixSuffix splits content at a mid-file cursor into the text
// before and after — the move that distinguishes FIM from chat.
func TestExtractPrefixSuffix(t *testing.T) {
	content := "line0\nline1\nline2"
	// Cursor on line 1, col 3 → after "lin" of "line1".
	prefix, suffix := extractPrefixSuffix(content, 1, 3)

	wantPrefix := "line0\nlin"
	wantSuffix := "e1\nline2"
	if prefix != wantPrefix {
		t.Errorf("prefix = %q, want %q", prefix, wantPrefix)
	}
	if suffix != wantSuffix {
		t.Errorf("suffix = %q, want %q", suffix, wantSuffix)
	}
	// Round-trip: prefix + suffix must reconstruct the original file exactly.
	if prefix+suffix != content {
		t.Errorf("prefix+suffix = %q, want %q", prefix+suffix, content)
	}
}

// extractPrefixSuffix clamps out-of-range cursors instead of panicking, so a
// stale editor position is tolerated.
func TestExtractPrefixSuffixClamps(t *testing.T) {
	content := "abc\ndef"
	// Line and col both past the end → cursor lands at EOF.
	prefix, suffix := extractPrefixSuffix(content, 99, 99)
	if prefix != content {
		t.Errorf("clamped prefix = %q, want whole content %q", prefix, content)
	}
	if suffix != "" {
		t.Errorf("clamped suffix = %q, want empty", suffix)
	}
}

// (2) buildFimPrompt embeds prefix and suffix inside the provider's sentinel
// tokens, in PSM order, ending on the middle token.
func TestBuildFimPrompt(t *testing.T) {
	tmpl := fimTemplates["starcoder2"]
	got := buildFimPrompt(tmpl, "PRE", "SUF")
	want := "<fim_prefix>PRE<fim_suffix>SUF<fim_middle>"
	if got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	// The prompt must end with the middle token so the model continues after it.
	if !strings.HasSuffix(got, tmpl.Mid) {
		t.Errorf("prompt %q does not end with middle token %q", got, tmpl.Mid)
	}
	// The codestral template uses the pipe form — a different vocabulary.
	if c := buildFimPrompt(fimTemplates["codestral"], "P", "S"); !strings.Contains(c, "<|fim_middle|>") {
		t.Errorf("codestral prompt %q missing pipe-form middle token", c)
	}
}

// (3) postProcess stops at the closing bracket that balances the prefix's scope,
// dropping the runaway tail the model generated after it.
func TestPostProcessStopsAtBracket(t *testing.T) {
	// The completion finishes a call `bar)` then runs into the enclosing block.
	raw := "bar)\n\treturn nil\n}\nfunc other() {}"
	got := postProcess(raw, "")
	want := "bar)"
	if got != want {
		t.Errorf("postProcess = %q, want %q (should stop at unmatched ')')", got, want)
	}

	// Brackets opened *inside* the completion are kept balanced, not truncated.
	balanced := "foo(x, y)"
	if got := postProcess(balanced, ""); got != balanced {
		t.Errorf("postProcess = %q, want %q (balanced brackets kept)", got, balanced)
	}
}

// (4) postProcess trims the tail of the completion that overlaps the suffix, so
// inserting it never duplicates code that already follows the cursor.
func TestPostProcessTrimsSuffixOverlap(t *testing.T) {
	// Model completes `value` AND re-types the next existing line `})`.
	raw := "value"
	suffix := "\n\t})"
	// `value` doesn't overlap `})`, so it survives untouched.
	if got := postProcess(raw, suffix); got != "value" {
		t.Errorf("postProcess = %q, want %q", got, "value")
	}

	// Now the model duplicates the suffix's first line at its tail.
	raw2 := "x := compute()\nreturn x"
	suffix2 := "return x\n}"
	got := postProcess(raw2, suffix2)
	if strings.Contains(got, "return x") {
		t.Errorf("postProcess = %q still contains the duplicated suffix line %q", got, "return x")
	}
	if got != "x := compute()" {
		t.Errorf("postProcess = %q, want %q (overlap trimmed)", got, "x := compute()")
	}
}

// (5) An empty / whitespace-only completion yields "" — there is nothing to
// insert. Also covers the provider returning nothing for an empty file.
func TestPostProcessEmptyCompletion(t *testing.T) {
	if got := postProcess("", "suffix"); got != "" {
		t.Errorf("postProcess(empty) = %q, want empty", got)
	}
	if got := postProcess("   \n\t ", "suffix"); got != "" {
		t.Errorf("postProcess(whitespace) = %q, want empty", got)
	}

	// End-to-end: an empty file through the fake provider produces no suggestion.
	out, err := Complete(context.Background(), newFakeProvider("anything"), "", 0, 0)
	if err != nil {
		t.Fatalf("Complete returned error: %v", err)
	}
	if out != "" {
		t.Errorf("Complete(empty file) = %q, want empty", out)
	}
}

// postProcess strips leaked FIM sentinel tokens before any other step.
func TestPostProcessStripsStopTokens(t *testing.T) {
	raw := "real code<|endoftext|>garbage after"
	if got := postProcess(raw, ""); got != "real code" {
		t.Errorf("postProcess = %q, want %q (stop token cut)", got, "real code")
	}
}

// Complete drives the whole pipeline against the fake provider and inserts a
// clean, bracket-stopped, overlap-trimmed completion at the cursor.
func TestCompleteEndToEnd(t *testing.T) {
	content := "func add(a, b int) int {\n\treturn a \n}"
	// fake infill overruns past the value into the closing brace + junk.
	p := newFakeProvider("+ b\n}\n// junk")
	out, err := Complete(context.Background(), p, content, 1, 9)
	if err != nil {
		t.Fatalf("Complete error: %v", err)
	}
	if !strings.Contains(out, "+ b") {
		t.Errorf("Complete = %q, want it to contain the real infill %q", out, "+ b")
	}
	if strings.Contains(out, "junk") {
		t.Errorf("Complete = %q must not contain the runaway tail", out)
	}
}

// The AnthropicProvider FIM method is a documented network seam: offline it must
// error rather than pretend to call a model.
func TestAnthropicProviderIsSeam(t *testing.T) {
	p := &AnthropicProvider{Model: "codestral-latest"}
	if _, err := p.FIM(context.Background(), FimRequest{Prefix: "x", Suffix: "y"}); err == nil {
		t.Error("AnthropicProvider.FIM returned nil error; want seam error offline")
	}
	// It still reports a valid template so buildFimPrompt works against it.
	if p.FimTemplate().Mid == "" {
		t.Error("AnthropicProvider.FimTemplate has empty middle token")
	}
}
