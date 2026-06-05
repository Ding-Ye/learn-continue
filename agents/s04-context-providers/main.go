package main

// main.go — a tiny demo of the @-mention plugin system. It builds a Registry
// with @file and @currentDir, parses a user line for mentions, runs each
// resolved provider, and prints the enriched prompt that would be sent to the
// model (the chat call itself is s01's job).
//
//	usage: s04 [-dir ROOT] "<line with @mentions>"
//	       s04 -list
//
// Examples:
//	s04 "summarize @file provider.go"
//	s04 "what's here? @currentDir ."
//	s04 "compare @file provider.go and @file context.go"

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	dir := flag.String("dir", ".", "workspace root that @file / @currentDir resolve against")
	list := flag.Bool("list", false, "list registered context providers and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"usage: s04 [-dir ROOT] \"<line with @mentions>\"\n\n"+
				"  Resolves @-mentions to context providers and prints the enriched prompt.\n\n"+
				"  Providers:\n"+
				"    @file <path>       read a file, inject it fenced\n"+
				"    @currentDir <dir>  list a directory's entries\n\n"+
				"  Examples:\n"+
				"    s04 \"summarize @file provider.go\"\n"+
				"    s04 \"what is here @currentDir .\"\n"+
				"    s04 -list\n")
	}
	flag.Parse()

	// Build the registry — the one place that knows which @-providers exist.
	reg := NewRegistry()
	must(reg.Register(NewFileContextProvider(*dir)))
	must(reg.Register(NewCurrentDirContextProvider(*dir)))

	if *list {
		fmt.Println("Registered context providers:")
		for _, name := range reg.Names() {
			p, _ := reg.Resolve(name)
			fmt.Printf("  @%-12s %s — %s\n", p.Name(), p.Title(), p.Description())
		}
		return
	}

	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	line := strings.Join(flag.Args(), " ")

	enriched, err := reg.Enrich(context.Background(), line)
	if err != nil {
		fmt.Fprintln(os.Stderr, "enrich error:", err)
		os.Exit(1)
	}

	// Surface non-fatal warnings (unknown @name, read errors) to stderr.
	for _, w := range enriched.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}

	// Print the composed prompt — each context item as a [system] block, then
	// the user's residual question as [user]. This is exactly what s01's Chat
	// would receive once you wire the two together.
	fmt.Printf("Resolved %d context item(s) from %d mention(s).\n\n",
		len(enriched.Items), countMentions(line))
	for _, m := range enriched.Messages {
		fmt.Printf("[%s]\n%s\n\n", m.Role, m.Content[0].Text)
	}
}

func countMentions(line string) int {
	ms, _ := ParseMentions(line)
	return len(ms)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}
