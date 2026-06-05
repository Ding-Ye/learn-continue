package main

import (
	"fmt"
	"os"
	"strings"
)

// main.go — a tiny demo of the streaming edit pipeline. It takes a hard-coded
// "original" file and a hard-coded "rewritten" version (what a model would
// stream back), runs them through streamDiffLines, prints each DiffLine the
// moment it arrives (the live-diff the IDE renders), then prints the file that
// apply() reconstructs by keeping new+same and dropping old.
//
// No network, no API key: the "model output" is just a slice of strings fed
// through a channel, exactly like the tests. Run with `-v` to also show the
// before/after blocks side by side.
func main() {
	verbose := false
	for _, a := range os.Args[1:] {
		if a == "-v" || a == "--verbose" {
			verbose = true
		}
	}

	// The original code on disk.
	original := []string{
		"package greet",
		"",
		"func Hello(name string) string {",
		"\treturn \"Hi \" + name",
		"}",
	}

	// What the model streams back: it renames the greeting, fixes the indentation
	// style, and appends a new helper function. A realistic edit touches some
	// lines, leaves others alone, and adds new ones.
	rewritten := []string{
		"package greet",
		"",
		"func Hello(name string) string {",
		"\treturn \"Hello, \" + name + \"!\"",
		"}",
		"",
		"func Goodbye(name string) string {",
		"\treturn \"Bye \" + name",
		"}",
	}

	fmt.Fprintf(os.Stderr, "diffing %d original lines against a %d-line rewrite stream\n",
		len(original), len(rewritten))

	if verbose {
		fmt.Fprintln(os.Stderr, "\n--- original ---")
		fmt.Fprintln(os.Stderr, strings.Join(original, "\n"))
		fmt.Fprintln(os.Stderr, "--- rewrite stream ---")
		fmt.Fprintln(os.Stderr, strings.Join(rewritten, "\n"))
	}

	// Run the streaming differ. We tee the diff lines: print them live AND
	// collect them so we can apply afterward.
	fmt.Println("\nstreaming diff:")
	collected := make(chan DiffLine, len(original)+len(rewritten))
	diff := streamDiffLines(original, sliceToChan(rewritten))
	for dl := range diff {
		fmt.Printf("%s %s\n", marker(dl.Type), dl.Line)
		collected <- dl
	}
	close(collected)

	// Apply the diff (accept everything) to materialize the edited file.
	result := apply(collected)
	fmt.Println("\napplied result:")
	fmt.Println(result)
}

// marker renders the gutter symbol an IDE would show for each diff line:
// "+" for added, "-" for removed, " " for unchanged.
func marker(t DiffType) string {
	switch t {
	case DiffNew:
		return "+"
	case DiffOld:
		return "-"
	default:
		return " "
	}
}
