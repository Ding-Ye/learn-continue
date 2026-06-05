package main

// context.go — the @-mention plugin engine: a Registry that resolves `@name`
// to a ContextProvider, a parser that pulls `@name query` out of a user line,
// and the glue that turns resolved ContextItems into prompt messages.
//
// This is the Go mirror of two upstream pieces working together:
//   - core/context/index.ts        BaseContextProvider (the interface)
//   - core/context/providers/index.ts
//         Providers[] + contextProviderClassFromName(name)  (the registry)
//
// Upstream registers providers in a static array and finds one by matching
// `cls.description.title === name`. We use a `map[string]ContextProvider`
// keyed by Name() — same lookup, with O(1) dispatch instead of a linear scan.

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Registry holds the set of available context providers, keyed by their
// `@name` handle. It is the single place that knows which providers exist;
// everything else dispatches through it, so adding a provider is a one-line
// Register call — never an edit to a switch.
//
// (Upstream equivalent: the exported `Providers` array in
// core/context/providers/index.ts, searched by contextProviderClassFromName.)
type Registry struct {
	providers map[string]ContextProvider
}

// NewRegistry returns an empty registry ready for Register calls.
func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]ContextProvider)}
}

// Register adds a provider under its Name(). A duplicate name is a programming
// error (two plugins fighting over `@file`), so we report it rather than
// silently clobbering — upstream's array would simply hold both and let the
// first win, which is exactly the surprise we want to surface.
func (r *Registry) Register(p ContextProvider) error {
	name := p.Name()
	if name == "" {
		return fmt.Errorf("context provider has empty name")
	}
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("context provider %q already registered", name)
	}
	r.providers[name] = p
	return nil
}

// Resolve looks up a provider by the name typed after `@`. The bool return is
// the idiomatic Go "comma-ok" so callers can distinguish "no such provider"
// from a provider that legitimately returns no items.
// (Upstream: contextProviderClassFromName — find by description.title.)
func (r *Registry) Resolve(name string) (ContextProvider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// Names returns the registered handles, sorted, for help text / menus.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.providers))
	for n := range r.providers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ---------------------------------------------------------------- @-mention parsing

// Mention is one `@name query` extracted from a user line. Query is the text
// that follows the handle up to the next `@` or end of line, trimmed. For
// `@file src/main.go` → {Name:"file", Query:"src/main.go"}.
type Mention struct {
	Name  string
	Query string
}

// ParseMentions scans a line and returns every `@name query` it finds, plus
// the line with all mentions stripped out (the user's "plain" prose). This is
// the front half of upstream's mention handling: the GUI tokenizes `@`-spans,
// then the core resolves each to a provider before composing the prompt.
//
// Rules (kept deliberately small but realistic):
//   - a mention starts at an `@` that begins the line or follows whitespace
//     (so an email "a@b.com" is NOT a mention),
//   - the handle is the run of [A-Za-z0-9_-] right after `@`,
//   - the query is the single whitespace-delimited token after the handle
//     (the path/arg, e.g. "src/main.go" in `@file src/main.go`); the words
//     after that are prose, so several mentions can share one line.
//
// Returning the residual text lets the caller keep the user's actual question
// separate from the directives, exactly as upstream strips the chips out of
// the editor value before sending.
func ParseMentions(line string) (mentions []Mention, residual string) {
	var prose strings.Builder
	runes := []rune(line)
	i := 0
	for i < len(runes) {
		// Is this `@` a mention start? It must be at line start or after space,
		// and be followed by at least one handle character.
		atStart := i == 0 || isSpace(runes[i-1])
		if runes[i] == '@' && atStart && i+1 < len(runes) && isHandleChar(runes[i+1]) {
			i++ // consume '@'
			// Read the handle.
			start := i
			for i < len(runes) && isHandleChar(runes[i]) {
				i++
			}
			name := string(runes[start:i])

			// Skip the single space between the handle and its argument.
			if i < len(runes) && isSpace(runes[i]) {
				i++
			}
			// Read the query: the one whitespace-delimited token right after the
			// handle (e.g. the path in `@file src/main.go`). Everything past it
			// is ordinary prose, so two mentions can share a line and the words
			// between them survive as the user's question.
			qStart := i
			for i < len(runes) && !isSpace(runes[i]) {
				i++
			}
			query := string(runes[qStart:i])
			mentions = append(mentions, Mention{Name: name, Query: query})
			continue
		}
		prose.WriteRune(runes[i])
		i++
	}
	return mentions, strings.TrimSpace(collapseSpaces(prose.String()))
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// isHandleChar matches the characters allowed in a provider handle.
func isHandleChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r == '_' || r == '-'
}

// collapseSpaces squeezes internal runs of spaces left behind after removing
// mentions, so the residual prose reads naturally.
func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ---------------------------------------------------------------- enrichment

// EnrichedPrompt is the result of resolving a user line: the context messages
// to prepend, the cleaned-up user message, and any warnings (e.g. an unknown
// `@name` we skipped). Carrying warnings instead of failing hard matches
// upstream's non-fatal philosophy — a typo'd mention shouldn't abort the chat.
type EnrichedPrompt struct {
	Messages []Message
	Items    []ContextItem
	Warnings []string
}

// Enrich parses the line for @-mentions, runs each resolved provider, and
// composes the messages for a chat turn: one system message per ContextItem
// (the injected context) followed by the user's residual question. An unknown
// or failing provider is recorded as a warning and skipped, not fatal.
//
// This is the s04 payoff — the pluggable input-enrichment layer that sits
// *ahead* of the s01 chat call. Upstream does the same: gather ContextItems
// from each mentioned provider, then prepend them before model.streamChat.
func (r *Registry) Enrich(ctx context.Context, line string) (EnrichedPrompt, error) {
	mentions, residual := ParseMentions(line)

	var out EnrichedPrompt
	for _, m := range mentions {
		provider, ok := r.Resolve(m.Name)
		if !ok {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("no context provider named @%s (skipped)", m.Name))
			continue
		}
		items, err := provider.GetContextItems(ctx, m.Query)
		if err != nil {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("@%s failed: %v (skipped)", m.Name, err))
			continue
		}
		out.Items = append(out.Items, items...)
	}

	// Prepend each context item as a system message, then the user's question.
	out.Messages = BuildPrompt(out.Items, residual)
	return out, nil
}

// BuildPrompt turns resolved context items + the user's text into the message
// list sent to the model. Each item becomes its own system message so the
// model sees clearly-delimited context blocks; the user's prose comes last.
// (Upstream injects ContextItems ahead of the user turn the same way.)
func BuildPrompt(items []ContextItem, userText string) []Message {
	msgs := make([]Message, 0, len(items)+1)
	for _, it := range items {
		header := it.Name
		if it.Description != "" {
			header = it.Name + " — " + it.Description
		}
		msgs = append(msgs, textMessage("system", header+"\n"+it.Content))
	}
	if userText != "" {
		msgs = append(msgs, textMessage("user", userText))
	}
	return msgs
}
