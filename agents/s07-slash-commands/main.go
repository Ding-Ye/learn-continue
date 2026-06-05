package main

// main.go — a tiny REPL that dispatches slash commands. It registers /edit,
// /commit, /help, and one YAML-style custom command, then reads lines from
// stdin: a line starting with "/" is parsed and run as a command, anything else
// is treated as ordinary chat (streamed through the same provider). This is the
// Go mirror of streamChat.ts's "slash command or free chat?" fork.
//
//	usage: s07              # interactive REPL
//	       s07 -list        # list commands and exit
//	       echo "/help" | s07
//
// No network: the demo uses the offline FakeProvider so /commit and free chat
// both stream without an API key. Swap in s02's AnthropicProvider behind the
// same LLM interface for real replies.

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	list := flag.Bool("list", false, "list registered slash commands and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"usage: s07 [-list]\n\n"+
				"  A REPL that dispatches slash commands. Lines starting with '/' run a\n"+
				"  command; anything else is streamed as ordinary chat.\n\n"+
				"  Commands: /edit <instruction>, /commit [guidance], /summarize <text>, /help\n\n"+
				"  Examples:\n"+
				"    echo '/help'                | go run .\n"+
				"    echo '/edit make it faster' | go run .\n"+
				"    echo 'hello there'          | go run .\n")
	}
	flag.Parse()

	// One offline provider drives both /commit and free chat.
	llm := &FakeProvider{}

	// Build the registry — the one place that knows which commands exist.
	reg := NewRegistry()
	must(reg.Register(EditCommand{}))
	must(reg.Register(CommitCommand{}))
	// A custom, config-defined command (the YAML path) — no Go code per command.
	must(reg.Register(convertCustomCommand(SlashCommand{
		Name:        "/summarize",
		Description: "Summarize the given text in one sentence",
		Prompt:      "Summarize the following in one sentence:\n{{input}}",
	}, llm)))
	// /help must see its siblings, so it is registered last with a registry ref.
	must(reg.Register(NewHelpCommand(reg)))

	if *list {
		fmt.Println("Registered slash commands:")
		for _, c := range reg.Commands() {
			fmt.Printf("  /%-10s %s\n", c.Name(), c.Description())
		}
		return
	}

	// Demo context items — in a full agent these come from s04's @-mentions or
	// s05's retrieval; here a fixed snippet shows how a command folds them in.
	cctx := CommandContext{
		LLM: llm,
		ContextItems: []ContextItem{{
			Name:        "main.go",
			Description: "the current file",
			Content:     "```go\nfunc add(a, b int) int { return a + b }\n```",
		}},
	}

	fmt.Fprintln(os.Stderr, "s07 REPL — type a /command or a chat line (Ctrl-D to exit). Try /help.")
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		runLine(context.Background(), reg, llm, cctx, line)
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "read error:", err)
		os.Exit(1)
	}
}

// runLine dispatches one input line: a slash command goes through the registry,
// anything else is streamed as a normal chat turn — the two arms of the
// dispatcher. Both end up draining the same <-chan StreamChunk.
func runLine(ctx context.Context, reg *Registry, llm LLM, cctx CommandContext, line string) {
	ch, isSlash, err := reg.Dispatch(ctx, line, cctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return
	}
	if !isSlash {
		// Free chat — the s01 path: stream the line straight to the model.
		var cerr error
		ch, cerr = llm.StreamChat(ctx, []Message{textMessage("user", line)})
		if cerr != nil {
			fmt.Fprintln(os.Stderr, "error:", cerr)
			return
		}
	}
	drain(ch)
}

// drain prints a command's streamed output, surfacing a trailing error chunk to
// stderr. This is the consumer side of the AsyncGenerator-as-channel model.
func drain(ch <-chan StreamChunk) {
	for chunk := range ch {
		if chunk.Err != nil {
			fmt.Fprintln(os.Stderr, "\nstream error:", chunk.Err)
			return
		}
		fmt.Print(chunk.Text)
	}
	fmt.Println()
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}
