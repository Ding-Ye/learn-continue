package main

// main.go — the CLI demo. Index a directory, then retrieve the top-k chunks for
// a query, using the offline toy embedder (no API key, no network).
//
//	usage: s05 -dir <path> -query "<text>" [-k N]
//
// This is the @codebase pipeline end to end: walk → chunk → embed → store, then
// embed the query and rank. The real Continue runs the same shape against a
// real embedding model + LanceDB; here every box is a dependency-free stand-in
// (see provider.go's FIDELITY GAP note).

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
)

func main() {
	dir := flag.String("dir", ".", "directory to index (walked recursively)")
	query := flag.String("query", "", "search query to retrieve chunks for")
	k := flag.Int("k", 3, "number of top chunks to return")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"usage: s05 -dir <path> -query \"<text>\" [-k N]\n\n"+
				"  Index a directory of source files, then retrieve the top-k\n"+
				"  chunks most relevant to -query. Uses a deterministic offline\n"+
				"  embedder (no API key required).\n\n"+
				"  Example:\n"+
				"    s05 -dir . -query \"cosine similarity search\" -k 3\n")
	}
	flag.Parse()

	if *query == "" {
		flag.Usage()
		os.Exit(2)
	}

	// Build the index: walk the dir, chunk every file, embed each chunk.
	ix := NewIndex(nil) // nil → offline toyEmbedder
	if err := ix.IndexDir(*dir); err != nil {
		log.Fatalf("index %s: %v", *dir, err)
	}
	fmt.Fprintf(os.Stderr, "indexed %d chunks from %s\n", ix.Len(), *dir)

	// Retrieve: embed the query, rank by cosine + keyword, take the top-k.
	items := ix.Search(context.Background(), *query, *k)
	if len(items) == 0 {
		fmt.Println("(no results)")
		return
	}

	for i, item := range items {
		fmt.Printf("%d. %s\n", i+1, item.Name)
		fmt.Printf("   %s\n", item.Content)
	}
}
