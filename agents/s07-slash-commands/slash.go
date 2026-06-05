package main

// slash.go — the engine: the Command contract, a Registry that resolves a
// leading "/name", the parser that splits "/name args" off a user line, and a
// FakeProvider so the streaming path runs offline.
//
// The shape mirrors upstream's two-layer design (see commands.go for the
// declarative SlashCommand → runnable Command bridge):
//
//   - Upstream a command is an object { name, description, run } where `run` is
//     an async generator: run(ctx) yields strings/chat-message deltas.
//     (core/index.d.ts SlashCommand; core/commands/slash/built-in-legacy/*.ts.)
//   - Here `Command` is an interface with Run(ctx, input, cctx) returning a
//     <-chan StreamChunk — the Go analogue of that async generator.
//
// The dispatcher (core/llm/streamChat.ts L54-115) finds the command by name and
// drives its generator; Registry.Dispatch is the Go mirror of that branch.

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// CommandContext is the dependency bundle handed to a command at run time —
// the Go analogue of the object upstream's run() destructures
// ({ input, llm, contextItems, history, ... }). We keep the three that matter
// for teaching: the parsed args, any resolved context items, and the LLM a
// command may stream through. A command that doesn't stream simply ignores LLM.
type CommandContext struct {
	// Input is the text after "/name" — the command's arguments.
	Input string
	// ContextItems are snippets resolved ahead of time (s04's job), folded into
	// the composed prompt. Empty is fine.
	ContextItems []ContextItem
	// LLM is the provider a command streams through. May be nil for commands
	// that only transform the prompt and never call a model.
	LLM LLM
}

// Command is the runnable contract every slash command satisfies — the single
// interface the Registry dispatches on, never a concrete type. Adding /share or
// /test means writing one more implementer, not editing a switch.
//
// Upstream: the { name, description, run } object in
// core/commands/slash/built-in-legacy/*.ts.
type Command interface {
	// Name is the handle typed after "/", with no leading slash (e.g. "edit").
	// It must be unique within a registry; the parser dispatches on this string.
	Name() string

	// Description is the one-line help shown by /help (upstream: .description).
	Description() string

	// Run executes the command and streams its output. `input` is the text
	// after "/name"; cctx carries context items + the LLM. The returned channel
	// is closed when the command is done; a fatal error arrives as a final
	// StreamChunk{Err: ...}. ctx allows cancellation, mirroring upstream's
	// AbortSignal threaded through run().
	Run(ctx context.Context, input string, cctx CommandContext) (<-chan StreamChunk, error)
}

// Registry holds the set of available commands, keyed by name (no slash). This
// is the Go mirror of the slash-command lookup in streamChat.ts:
//
//	const slashCommand = config.slashCommands?.find(sc => sc.name === command.name)
//
// upstream does a linear .find(); we use a map for O(1) Resolve.
type Registry struct {
	commands map[string]Command
}

// NewRegistry returns an empty Registry ready for Register calls.
func NewRegistry() *Registry {
	return &Registry{commands: map[string]Command{}}
}

// Register adds a command under its Name(); a leading slash is tolerated and
// stripped (so Register works whether you name it "edit" or "/edit"). A
// duplicate name is an error, not a silent clobber.
func (r *Registry) Register(c Command) error {
	name := strings.TrimPrefix(c.Name(), "/")
	if name == "" {
		return fmt.Errorf("slash command has empty name")
	}
	if _, exists := r.commands[name]; exists {
		return fmt.Errorf("slash command %q already registered", name)
	}
	r.commands[name] = c
	return nil
}

// Resolve looks up a command by name (a leading slash is stripped first).
// comma-ok so the caller can distinguish "no such command" from a real one.
func (r *Registry) Resolve(name string) (Command, bool) {
	c, ok := r.commands[strings.TrimPrefix(name, "/")]
	return c, ok
}

// Names returns the registered command names, sorted, for /help and -list.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.commands))
	for n := range r.commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Commands returns the registered commands, ordered by name. Used by /help to
// print "name — description" lines without the help command knowing concrete
// types.
func (r *Registry) Commands() []Command {
	out := make([]Command, 0, len(r.commands))
	for _, n := range r.Names() {
		out = append(out, r.commands[n])
	}
	return out
}

// ParseSlash splits a user line into a command name and its arguments. A slash
// command is only recognized when the line *starts* with "/", mirroring the
// dispatcher's "is this a command or free chat?" check. The name is the first
// token after the slash; everything after the first space is the input.
//
//	"/edit make it faster"  -> ("edit", "make it faster", true)
//	"/help"                 -> ("help", "",               true)
//	"just chatting"         -> ("",     "just chatting",  false)
//
// Returning ok=false (not an error) lets the caller fall through to plain chat,
// exactly the s01 path — the else-branch of streamChat.ts.
func ParseSlash(line string) (name, input string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "/") {
		return "", line, false
	}
	body := strings.TrimPrefix(trimmed, "/")
	// Split into the command token and the rest (the args).
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		name = body[:i]
		input = strings.TrimSpace(body[i+1:])
	} else {
		name = body
		input = ""
	}
	if name == "" {
		// A bare "/" or "/  " is not a command.
		return "", line, false
	}
	return name, input, true
}

// Dispatch is the heart of the chapter — the Go mirror of streamChat.ts's
// legacy-slash-command branch (L54-115). It parses the line; if it's a slash
// command it resolves and runs it, otherwise it reports ok=false so the caller
// can treat the line as ordinary chat. An unknown "/name" is a clean error, not
// a panic — matching upstream's `throw new Error("Unknown slash command ...")`.
func (r *Registry) Dispatch(ctx context.Context, line string, cctx CommandContext) (out <-chan StreamChunk, ok bool, err error) {
	name, input, isSlash := ParseSlash(line)
	if !isSlash {
		// Not a command — caller should stream this as a normal chat turn.
		return nil, false, nil
	}
	cmd, found := r.Resolve(name)
	if !found {
		return nil, true, fmt.Errorf("unknown slash command /%s (try /help)", name)
	}
	cctx.Input = input
	ch, runErr := cmd.Run(ctx, input, cctx)
	return ch, true, runErr
}

// ---------------------------------------------------------------- helpers

// streamString is the trivial single-chunk stream used by commands that only
// compose a prompt and don't call a model (e.g. /edit, /help): it sends `text`
// then closes. Returning a channel keeps every command uniform — the caller
// drains a <-chan StreamChunk regardless of whether a model was involved.
func streamString(text string) <-chan StreamChunk {
	ch := make(chan StreamChunk, 1)
	ch <- StreamChunk{Type: "text", Text: text}
	close(ch)
	return ch
}

// ---------------------------------------------------------------- FakeProvider

// FakeProvider is a deterministic, offline LLM used by the demo and tests so the
// streaming path (e.g. /commit) needs no network or API key. It echoes a fixed
// transformation of the composed prompt, split into word-sized chunks so the
// channel behaves like a real token stream. The real Anthropic/OpenAI providers
// from s02 slot in behind the same LLM interface unchanged.
type FakeProvider struct {
	// Reply, if set, is streamed verbatim (word by word). If empty, the provider
	// echoes the last user message so tests can assert on the composed prompt.
	Reply string
}

// compile-time proof FakeProvider satisfies the LLM contract.
var _ LLM = (*FakeProvider)(nil)

// StreamChat streams Reply (or the last user message) as space-split chunks.
func (f *FakeProvider) StreamChat(ctx context.Context, messages []Message) (<-chan StreamChunk, error) {
	reply := f.Reply
	if reply == "" {
		// Echo the final user turn so a test can read back the composed prompt.
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "user" && len(messages[i].Content) > 0 {
				reply = "echo: " + messages[i].Content[0].Text
				break
			}
		}
	}

	ch := make(chan StreamChunk)
	go func() {
		defer close(ch)
		for i, word := range strings.Fields(reply) {
			sep := ""
			if i > 0 {
				sep = " "
			}
			select {
			case <-ctx.Done():
				ch <- StreamChunk{Type: "done", Err: ctx.Err()}
				return
			case ch <- StreamChunk{Type: "text", Text: sep + word}:
			}
		}
		ch <- StreamChunk{Type: "done"}
	}()
	return ch, nil
}
