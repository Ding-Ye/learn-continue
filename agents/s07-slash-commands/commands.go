package main

// commands.go — three concrete commands plus the declarative→runnable bridge.
//
//   /edit    composes an edit prompt from context items + the instruction, and
//            returns it (the model call is the agent loop's job; /edit is pure
//            prompt composition — the payoff teaches s09's edit pipeline).
//   /commit  STREAMS a reply: it builds a "write a commit message" prompt and
//            drives the LLM, mirroring core/.../built-in-legacy/commit.ts.
//   /help    lists the registry's commands — a command that reads the registry.
//
// templateCommand is the bridge from a declarative SlashCommand (a YAML-style
// { name, description, prompt } the user can define without code) to a runnable
// Command, mirroring convertCustomCommandToSlashCommand + the dispatcher that
// runs its prompt template. {{input}} and {{context}} are interpolated at run
// time.

import (
	"context"
	"fmt"
	"strings"
)

// compile-time proof all commands satisfy the Command contract.
var (
	_ Command = (*EditCommand)(nil)
	_ Command = (*CommitCommand)(nil)
	_ Command = (*HelpCommand)(nil)
	_ Command = (*templateCommand)(nil)
)

// renderContext joins context items into a single fenced preamble, or "" when
// there are none. Each command that composes a prompt calls this so the model
// sees attributed context blocks ahead of the instruction — the same shape s04
// produced and upstream prepends before running a command.
func renderContext(items []ContextItem) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "// %s — %s\n%s\n\n", it.Name, it.Description, it.Content)
	}
	return strings.TrimRight(b.String(), "\n")
}

// ---------------------------------------------------------------- /edit

// EditCommand composes an instruction-to-edit prompt. It is the canonical
// "compose, don't call" command: it never touches the LLM — it produces the
// exact prompt the edit pipeline (s09) would send. This separation is why a
// slash command is a *prompt composer*, distinct from free chat.
type EditCommand struct{}

func (EditCommand) Name() string        { return "edit" }
func (EditCommand) Description() string { return "Compose an edit prompt for the given code" }

// Run builds: [context blocks] + a fixed instruction frame + the user's request.
// With no context items it still works — it just edits "the code above" that a
// later stage supplies. Returns a single-chunk stream (no model call here).
func (EditCommand) Run(_ context.Context, input string, cctx CommandContext) (<-chan StreamChunk, error) {
	if strings.TrimSpace(input) == "" {
		return nil, fmt.Errorf("/edit needs an instruction, e.g. /edit make it return an error")
	}
	var b strings.Builder
	if ctxBlock := renderContext(cctx.ContextItems); ctxBlock != "" {
		b.WriteString(ctxBlock)
		b.WriteString("\n\n")
	}
	// The instruction frame — terse, mirrors the edit prompt's intent.
	fmt.Fprintf(&b,
		"Rewrite the code above to satisfy this request, and reply with only the new code:\n%s",
		input)
	return streamString(b.String()), nil
}

// ---------------------------------------------------------------- /commit

// CommitCommand STREAMS a model reply. It is the canonical "compose AND call"
// command: it builds a commit-message prompt from the provided context (a diff,
// say) and drives the LLM, yielding deltas as they arrive — a faithful port of
// built-in-legacy/commit.ts.
type CommitCommand struct{}

func (CommitCommand) Name() string        { return "commit" }
func (CommitCommand) Description() string { return "Generate a commit message (streams via the LLM)" }

// Run composes the prompt then returns the provider's chunk channel directly, so
// the caller streams tokens live. A nil LLM is a clean error, not a panic.
func (CommitCommand) Run(ctx context.Context, input string, cctx CommandContext) (<-chan StreamChunk, error) {
	if cctx.LLM == nil {
		return nil, fmt.Errorf("/commit needs an LLM provider")
	}
	var b strings.Builder
	if ctxBlock := renderContext(cctx.ContextItems); ctxBlock != "" {
		b.WriteString(ctxBlock)
		b.WriteString("\n\n")
	}
	b.WriteString("Generate a one-line commit message for the changes above.")
	if strings.TrimSpace(input) != "" {
		fmt.Fprintf(&b, " Extra guidance: %s", input)
	}
	// Compose → call: the prompt becomes a user message and we stream the reply.
	return cctx.LLM.StreamChat(ctx, []Message{textMessage("user", b.String())})
}

// ---------------------------------------------------------------- /help

// HelpCommand lists every registered command. It is the one command that needs
// to see its siblings, so it holds a reference to the registry — and depends
// only on the Command interface (Name/Description), never concrete types.
type HelpCommand struct {
	reg *Registry
}

// NewHelpCommand wires /help to the registry whose commands it lists.
func NewHelpCommand(reg *Registry) *HelpCommand { return &HelpCommand{reg: reg} }

func (HelpCommand) Name() string        { return "help" }
func (HelpCommand) Description() string { return "List the available slash commands" }

// Run renders one "/name — description" line per command, sorted by name.
func (h *HelpCommand) Run(_ context.Context, _ string, _ CommandContext) (<-chan StreamChunk, error) {
	var b strings.Builder
	b.WriteString("Available slash commands:\n")
	for _, c := range h.reg.Commands() {
		fmt.Fprintf(&b, "  /%-8s %s\n", c.Name(), c.Description())
	}
	return streamString(strings.TrimRight(b.String(), "\n")), nil
}

// ---------------------------------------------------------------- custom (YAML)

// templateCommand is a runnable Command backed by a declarative SlashCommand —
// the path that lets a user add a command from config without writing Go. The
// Prompt template is interpolated with the user's input and rendered context at
// run time. Mirrors how upstream runs a custom command's prompt string.
type templateCommand struct {
	spec SlashCommand
	llm  LLM // optional; if set, the rendered prompt is streamed
}

func (t *templateCommand) Name() string        { return t.spec.Name }
func (t *templateCommand) Description() string { return t.spec.Description }

// Run interpolates the template and either streams it through the LLM (when one
// was provided) or returns the composed prompt as a single chunk.
func (t *templateCommand) Run(ctx context.Context, input string, cctx CommandContext) (<-chan StreamChunk, error) {
	prompt := renderTemplate(t.spec.Prompt, input, cctx.ContextItems)
	if t.llm != nil {
		return t.llm.StreamChat(ctx, []Message{textMessage("user", prompt)})
	}
	return streamString(prompt), nil
}

// renderTemplate substitutes {{input}} and {{context}} in a prompt template.
// {{input}} → the args after /name; {{context}} → the rendered context blocks.
// An absent placeholder is fine; we also append the input if the template names
// neither placeholder, so a bare-prose template still receives the user's text.
func renderTemplate(tmpl, input string, items []ContextItem) string {
	ctxBlock := renderContext(items)
	out := tmpl
	hadInput := strings.Contains(out, "{{input}}")
	out = strings.ReplaceAll(out, "{{input}}", input)
	out = strings.ReplaceAll(out, "{{context}}", ctxBlock)
	if !hadInput && strings.TrimSpace(input) != "" {
		out = strings.TrimRight(out, "\n") + "\n\n" + input
	}
	return out
}

// convertCustomCommand bridges a declarative SlashCommand to a runnable Command,
// the direct analogue of core/commands/slash/customSlashCommand.ts's
// convertCustomCommandToSlashCommand: strip any leading "/", carry name /
// description / prompt across. Pass llm=nil for a compose-only command, or a
// provider to stream the rendered prompt.
func convertCustomCommand(spec SlashCommand, llm LLM) *templateCommand {
	spec.Name = strings.TrimPrefix(spec.Name, "/")
	return &templateCommand{spec: spec, llm: llm}
}
