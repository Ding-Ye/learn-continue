package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// writeConfig writes JSON content to a fresh temp file and returns its path.
// Using t.TempDir keeps every test hermetic — no shared fixtures on disk.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

const twoRoleConfig = `{
  "models": [
    {"title": "Sonnet", "provider": "anthropic", "model": "claude-sonnet-4", "role": "chat"},
    {"title": "GPT-4o", "provider": "openai", "model": "gpt-4o", "role": "chat"},
    {"title": "Haiku", "provider": "anthropic", "model": "claude-haiku-4", "role": "edit"}
  ],
  "systemMessage": "hi"
}`

// (1) A valid config parses into the expected ConfigModel slice and settings.
func TestLoadValidConfig(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, twoRoleConfig))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := len(cfg.Models); got != 3 {
		t.Fatalf("model count = %d, want 3", got)
	}
	if cfg.Models[0].Title != "Sonnet" || cfg.Models[0].Provider != "anthropic" {
		t.Errorf("first model = %+v, want Sonnet/anthropic", cfg.Models[0])
	}
	if cfg.SystemMessage != "hi" {
		t.Errorf("systemMessage = %q, want %q", cfg.SystemMessage, "hi")
	}
}

// (2) SelectModel returns the first model declared for the requested role.
func TestSelectModelByRole(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, twoRoleConfig))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	chat, exact, err := cfg.SelectModel("chat")
	if err != nil {
		t.Fatalf("SelectModel(chat): %v", err)
	}
	if !exact {
		t.Error("chat should resolve from its own role, not a fallback")
	}
	if chat.Title != "Sonnet" {
		t.Errorf("chat model = %q, want %q (first chat entry, file order)", chat.Title, "Sonnet")
	}

	edit, _, err := cfg.SelectModel("edit")
	if err != nil {
		t.Fatalf("SelectModel(edit): %v", err)
	}
	if edit.Model != "claude-haiku-4" {
		t.Errorf("edit model = %q, want %q", edit.Model, "claude-haiku-4")
	}
}

// (3a) A role with no models falls back to the chat model (exact=false).
func TestSelectModelFallbackToChat(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, twoRoleConfig))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	model, exact, err := cfg.SelectModel("autocomplete") // not present
	if err != nil {
		t.Fatalf("SelectModel(autocomplete): %v", err)
	}
	if exact {
		t.Error("autocomplete has no entry; result must be a fallback (exact=false)")
	}
	if model.Title != "Sonnet" {
		t.Errorf("fallback model = %q, want chat default %q", model.Title, "Sonnet")
	}
}

// (3b) A model with an empty role defaults to "chat" (upstream's default-to-chat).
func TestEmptyRoleDefaultsToChat(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `{"models":[{"title":"Bare","provider":"fake","model":"m"}]}`))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	model, exact, err := cfg.SelectModel("chat")
	if err != nil {
		t.Fatalf("SelectModel(chat): %v", err)
	}
	if !exact || model.Title != "Bare" {
		t.Errorf("empty-role model = %q exact=%v, want Bare bucketed into chat", model.Title, exact)
	}
}

// (3c) When neither the role nor the chat fallback exists, it errors (no panic).
func TestSelectModelNoneErrors(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `{"models":[{"title":"E","provider":"openai","model":"e","role":"embed"}]}`))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, _, err := cfg.SelectModel("rerank"); err == nil {
		t.Fatal("expected an error when no role and no chat fallback exist")
	}
}

// (4) A missing file is an error, not a panic.
func TestLoadMissingFileErrors(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err == nil {
		t.Fatal("expected an error loading a missing config file")
	}
}

// (4b) Malformed JSON is an error, not a panic.
func TestLoadMalformedJSONErrors(t *testing.T) {
	if _, err := LoadConfig(writeConfig(t, `{ this is not json `)); err == nil {
		t.Fatal("expected a parse error for malformed JSON")
	}
}

// (5) Reload picks up a change written to the file after the handler was built.
func TestReloadPicksUpChange(t *testing.T) {
	path := writeConfig(t, twoRoleConfig)

	h, err := NewConfigHandler(path)
	if err != nil {
		t.Fatalf("NewConfigHandler: %v", err)
	}
	if h.TotalConfigReloads != 1 {
		t.Fatalf("initial reload count = %d, want 1", h.TotalConfigReloads)
	}

	before, _, err := h.SelectModel("chat")
	if err != nil {
		t.Fatalf("SelectModel before: %v", err)
	}
	if before.Title != "Sonnet" {
		t.Fatalf("chat before reload = %q, want Sonnet", before.Title)
	}

	// A listener should fire on the next successful reload.
	notified := 0
	h.OnConfigUpdate(func(*Config) { notified++ })

	// Rewrite the same path with GPT-4o first.
	const swapped = `{"models":[
		{"title":"GPT-4o","provider":"openai","model":"gpt-4o","role":"chat"},
		{"title":"Sonnet","provider":"anthropic","model":"claude-sonnet-4","role":"chat"}
	]}`
	if err := os.WriteFile(path, []byte(swapped), 0o644); err != nil {
		t.Fatalf("rewrite config: %v", err)
	}

	if err := h.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if h.TotalConfigReloads != 2 {
		t.Errorf("reload count = %d, want 2", h.TotalConfigReloads)
	}
	if notified != 1 {
		t.Errorf("listener fired %d times, want 1", notified)
	}

	after, _, err := h.SelectModel("chat")
	if err != nil {
		t.Fatalf("SelectModel after: %v", err)
	}
	if after.Title != "GPT-4o" {
		t.Errorf("chat after reload = %q, want GPT-4o (change not picked up)", after.Title)
	}
}

// (5b) A failed reload keeps the previous good config (graceful, no crash).
func TestReloadFailureKeepsPreviousConfig(t *testing.T) {
	path := writeConfig(t, twoRoleConfig)
	h, err := NewConfigHandler(path)
	if err != nil {
		t.Fatalf("NewConfigHandler: %v", err)
	}

	if err := os.WriteFile(path, []byte("{ broken"), 0o644); err != nil {
		t.Fatalf("corrupt config: %v", err)
	}
	if err := h.Reload(); err == nil {
		t.Fatal("expected reload error on corrupt config")
	}
	// The good config from construction must still be queryable.
	model, _, err := h.SelectModel("chat")
	if err != nil || model.Title != "Sonnet" {
		t.Errorf("after failed reload chat = %q (err=%v), want cached Sonnet", model.Title, err)
	}
}

// (6) The factory builds a working LLM for a known provider and streams a reply.
func TestBuildLLMAndStream(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, twoRoleConfig))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	llm, model, err := cfg.BuildLLM("chat")
	if err != nil {
		t.Fatalf("BuildLLM(chat): %v", err)
	}
	if model.Provider != "anthropic" {
		t.Errorf("resolved provider = %q, want anthropic", model.Provider)
	}

	ch, err := llm.StreamChat(context.Background(), []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	var text, sawDone = "", false
	for c := range ch {
		switch c.Type {
		case "text":
			text += c.Text
		case "done":
			sawDone = true
		}
	}
	if text == "" {
		t.Error("expected a non-empty offline reply")
	}
	if !sawDone {
		t.Error("expected a terminating done chunk")
	}
}

// (6b) An unknown provider name is a clean error, not a panic.
func TestBuildLLMUnknownProviderErrors(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `{"models":[{"title":"X","provider":"made-up","model":"m","role":"chat"}]}`))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, _, err := cfg.BuildLLM("chat"); err == nil {
		t.Fatal("expected an error for an unknown provider name")
	}
}
