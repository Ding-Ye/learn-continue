package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Test 1 — register a provider, then resolve it by name.
func TestRegistryRegisterAndResolve(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(NewFileContextProvider("")); err != nil {
		t.Fatalf("register: %v", err)
	}

	p, ok := reg.Resolve("file")
	if !ok {
		t.Fatal("expected @file to resolve, got not-found")
	}
	if p.Name() != "file" {
		t.Errorf("resolved provider name = %q, want %q", p.Name(), "file")
	}

	// A duplicate registration must be rejected, not silently clobber.
	if err := reg.Register(NewFileContextProvider("")); err == nil {
		t.Error("expected error registering @file twice, got nil")
	}
}

// Test 2 — the file provider returns the file's content, fenced.
func TestFileProviderReturnsContent(t *testing.T) {
	dir := t.TempDir()
	want := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}

	p := NewFileContextProvider(dir)
	items, err := p.GetContextItems(context.Background(), "hello.go")
	if err != nil {
		t.Fatalf("GetContextItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}

	it := items[0]
	if it.Name != "hello.go" {
		t.Errorf("Name = %q, want %q", it.Name, "hello.go")
	}
	// Content must be a fenced block tagged with the relative path and contain
	// the source body.
	if !strings.HasPrefix(it.Content, "```hello.go\n") {
		t.Errorf("Content not fenced with path: %q", it.Content)
	}
	if !strings.Contains(it.Content, "func main() {}") {
		t.Errorf("Content missing file body: %q", it.Content)
	}

	// A missing file is an error, not a panic.
	if _, err := p.GetContextItems(context.Background(), "nope.go"); err == nil {
		t.Error("expected error for missing file, got nil")
	}
}

// Test 3 — an unknown @name is a non-fatal warning, the chat still composes.
func TestEnrichUnknownMentionWarns(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(NewFileContextProvider(t.TempDir())); err != nil {
		t.Fatal(err)
	}

	// `@nosuch foo` parses as provider "nosuch" with arg "foo"; since no such
	// provider is registered it is skipped with a warning, and the surrounding
	// prose ("please summarize this") survives as the user's question.
	got, err := reg.Enrich(context.Background(), "please summarize this @nosuch foo")
	if err != nil {
		t.Fatalf("Enrich returned hard error: %v", err)
	}
	if len(got.Warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly 1", got.Warnings)
	}
	if !strings.Contains(got.Warnings[0], "nosuch") {
		t.Errorf("warning should name the bad provider: %q", got.Warnings[0])
	}
	// The residual question still survives as a user message (no context items
	// were resolved, so there are no system blocks).
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("expected one user message, got %+v", got.Messages)
	}
	if got.Messages[0].Content[0].Text != "please summarize this" {
		t.Errorf("residual = %q, want %q", got.Messages[0].Content[0].Text, "please summarize this")
	}
}

// Test 4 — the @-mention parser extracts name + query and the residual prose.
func TestParseMentions(t *testing.T) {
	cases := []struct {
		line     string
		wantN    int
		wantName string
		wantQ    string
		wantRes  string
	}{
		{"summarize @file src/main.go", 1, "file", "src/main.go", "summarize"},
		{"@currentDir .", 1, "currentDir", ".", ""},
		{"plain question, no mention", 0, "", "", "plain question, no mention"},
		// An email address is NOT a mention (no whitespace before '@').
		{"mail me at a@b.com please", 0, "", "", "mail me at a@b.com please"},
	}
	for _, c := range cases {
		ms, res := ParseMentions(c.line)
		if len(ms) != c.wantN {
			t.Errorf("%q: got %d mentions, want %d (%+v)", c.line, len(ms), c.wantN, ms)
			continue
		}
		if c.wantN > 0 {
			if ms[0].Name != c.wantName {
				t.Errorf("%q: name = %q, want %q", c.line, ms[0].Name, c.wantName)
			}
			if ms[0].Query != c.wantQ {
				t.Errorf("%q: query = %q, want %q", c.line, ms[0].Query, c.wantQ)
			}
		}
		if res != c.wantRes {
			t.Errorf("%q: residual = %q, want %q", c.line, res, c.wantRes)
		}
	}
}

// Test 5 — multiple mentions resolve, in order, into multiple context blocks.
func TestEnrichMultipleMentions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("AAA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("BBB"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	if err := reg.Register(NewFileContextProvider(dir)); err != nil {
		t.Fatal(err)
	}

	got, err := reg.Enrich(context.Background(),
		"diff @file a.txt against @file b.txt for me")
	if err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(got.Items))
	}
	// Two system blocks (a.txt, b.txt) + one trailing user message.
	if len(got.Messages) != 3 {
		t.Fatalf("messages = %d, want 3 (%+v)", len(got.Messages), got.Messages)
	}
	if got.Messages[0].Role != "system" || !strings.Contains(got.Messages[0].Content[0].Text, "AAA") {
		t.Errorf("first block should be a.txt: %+v", got.Messages[0])
	}
	if got.Messages[1].Role != "system" || !strings.Contains(got.Messages[1].Content[0].Text, "BBB") {
		t.Errorf("second block should be b.txt: %+v", got.Messages[1])
	}
	last := got.Messages[2]
	if last.Role != "user" || last.Content[0].Text != "diff against for me" {
		t.Errorf("user residual = %+v, want \"diff against for me\"", last)
	}
}

// Test 6 — the currentDir provider lists entries deterministically.
func TestCurrentDirProviderLists(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"z.go", "a.go"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	p := NewCurrentDirContextProvider(dir)
	items, err := p.GetContextItems(context.Background(), "")
	if err != nil {
		t.Fatalf("GetContextItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	body := items[0].Content
	// Sorted listing; directories carry a trailing slash.
	if !strings.Contains(body, "a.go") || !strings.Contains(body, "sub/") {
		t.Errorf("listing missing expected entries: %q", body)
	}
	if strings.Index(body, "a.go") > strings.Index(body, "z.go") {
		t.Errorf("entries not sorted: %q", body)
	}
}
