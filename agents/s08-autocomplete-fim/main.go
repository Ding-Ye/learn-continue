package main

// main.go — a tiny demo of FIM autocomplete. It places a cursor in the middle of
// a short Go snippet, shows the prefix/suffix split and the FIM prompt that a
// real model would receive, then runs the offline fakeProvider through the full
// pipeline and prints the post-processed completion.
//
// No API key, no network: the fakeProvider returns a canned (deliberately messy)
// infill so the post-processing steps have something to clean. Swap in
// AnthropicProvider (the network seam in provider.go) to talk to a real FIM
// model.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	line := flag.Int("line", 2, "0-based cursor line")
	col := flag.Int("col", 12, "0-based cursor column")
	verbose := flag.Bool("v", false, "show the prefix/suffix split and FIM prompt")
	flag.Parse()

	// A snippet whose cursor sits right after `return a` on line 2 (0-based),
	// inside an unfinished expression. The suffix already contains the closing
	// brace, so post-processing must stop at the bracket and not duplicate `}`.
	content := strings.Join([]string{
		"func add(a, b int) int {",
		"\t// sum the two operands",
		"\treturn a ",
		"}",
	}, "\n")

	// The fake "model" infills `+ b` — but as a real model would, it overruns:
	// it re-types the closing brace from the suffix and trails junk. post-process
	// stops at the bracket and trims the suffix overlap.
	provider := newFakeProvider("+ b\n}\n// trailing junk the model hallucinated")

	prefix, suffix := extractPrefixSuffix(content, *line, *col)

	if *verbose {
		fmt.Fprintln(os.Stderr, "── file ──")
		fmt.Fprintln(os.Stderr, content)
		fmt.Fprintf(os.Stderr, "\n── cursor at line %d, col %d ──\n", *line, *col)
		fmt.Fprintf(os.Stderr, "PREFIX <<<%s>>>\n", prefix)
		fmt.Fprintf(os.Stderr, "SUFFIX <<<%s>>>\n", suffix)
		fmt.Fprintln(os.Stderr, "\n── FIM prompt (what the model receives) ──")
		fmt.Fprintln(os.Stderr, buildFimPrompt(provider.FimTemplate(), prefix, suffix))
		fmt.Fprintln(os.Stderr, "\n── raw completion (what the model returns) ──")
		fmt.Fprintf(os.Stderr, "<<<%s>>>\n", provider.completion)
		fmt.Fprintln(os.Stderr, "\n── post-processed (what gets inserted) ──")
	}

	out, err := Complete(context.Background(), provider, content, *line, *col)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fim error:", err)
		os.Exit(1)
	}

	// Show the file with the completion spliced in at the cursor.
	fmt.Printf("completion: %q\n", out)
	fmt.Println("── result ──")
	fmt.Print(prefix)
	fmt.Print(out)
	fmt.Println(suffix)
}
