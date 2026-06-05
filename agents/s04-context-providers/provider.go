package main

// provider.go — the canonical types this chapter redeclares from the shared
// catalog. Each learn-continue session is its own Go module with no shared
// import path, so it copies *only* the slice of types it needs. s04 is the
// @-mention plugin layer, so the load-bearing type is ContextItem (what a
// provider returns) and the ContextProvider contract (who returns it).
//
// We keep the Message / ContentBlock shape from s01 so the enriched context
// can be threaded into a real chat turn — context.go's BuildPrompt shows how a
// resolved ContextItem becomes a system/user message the way upstream prepends
// retrieved items before calling the model.
//
// Upstream mapping:
//   ContextItem     ← core/index.d.ts ContextItem
//   ContextProvider ← core/context/index.ts BaseContextProvider / IContextProvider
//   Message/Block   ← core/index.d.ts ChatMessage, Anthropic role+content[] shape

import "context"

// ContextItem is a single retrieved context snippet — the unit every provider
// returns from GetContextItems. Upstream's ContextItem additionally carries an
// editing/uri payload and an `id`; we keep the three fields that matter for
// teaching (Name, Description, Content) plus an optional URI for provenance.
//
//	Name        — short label shown in the UI (e.g. a file's basename)
//	Description — one-line subtitle (e.g. the relative path)
//	Content     — the actual text injected into the prompt (often a fenced block)
//	URI         — optional source pointer (file path, mcp:// uri, …)
type ContextItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	URI         string `json:"uri,omitempty"`
}

// ContextProvider is the @-mention plugin contract. Every source the user can
// summon with `@name` — @file, @currentDir, @terminal, … — implements this one
// interface. Upstream's BaseContextProvider exposes a static `description`
// (title/displayTitle/type) plus `getContextItems(query, extras)`; we flatten
// `description` into three small methods and drop the `extras` dependency
// bundle (ide/llm/embeddings) since our providers are self-contained.
//
// The key design move — identical upstream and here — is that the registry
// depends only on this interface, never on a concrete provider. Adding @web or
// @docs means writing one more implementer, not editing a switch statement.
type ContextProvider interface {
	// Name is the handle the user types after `@` (e.g. "file"). It must be
	// unique within a registry; the parser dispatches on exactly this string.
	// (Upstream: description.title — the value matched in
	// contextProviderClassFromName.)
	Name() string

	// Title is the human-readable label for menus (upstream: displayTitle).
	Title() string

	// Description is the one-line help string shown next to the title
	// (upstream: description.description, e.g. "Type to search").
	Description() string

	// GetContextItems runs the provider for a given query (the text after
	// `@name`) and returns the snippets to inject. ctx allows cancellation,
	// mirroring upstream's reliance on an AbortSignal threaded via extras.
	// (Upstream: BaseContextProvider.getContextItems.)
	GetContextItems(ctx context.Context, query string) ([]ContextItem, error)
}

// ---------------------------------------------------------------- chat shape
//
// Carried over from s01 so a resolved ContextItem can be threaded into a real
// prompt (see context.go BuildPrompt). We only use the "text" block variant in
// s04; the tool fields stay for shape-compatibility with later sessions.

// Message is one conversation turn (Anthropic role + content[] wire shape).
type Message struct {
	Role    string         `json:"role"` // "user" | "assistant" | "system"
	Content []ContentBlock `json:"content"`
}

// ContentBlock is one item inside a message — a tagged union over Type.
type ContentBlock struct {
	Type string `json:"type"` // "text" | "tool_use" | "tool_result"
	Text string `json:"text,omitempty"`
}

// textMessage is a small constructor for a single-block text message.
func textMessage(role, text string) Message {
	return Message{Role: role, Content: []ContentBlock{{Type: "text", Text: text}}}
}
