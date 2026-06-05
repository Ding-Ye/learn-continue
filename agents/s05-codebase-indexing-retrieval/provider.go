package main

// provider.go — the small slice of shared types this chapter needs, plus the
// embedder seam. Each learn-continue session is a standalone Go module and
// redeclares only the canonical types it uses (no shared import path), so this
// file is the s05 copy of the curriculum's "Shared types catalog".
//
// s05 backs the @codebase context provider from s04 with a real embed-and-rank
// index instead of a static file read. The pipeline is:
//
//	walk dir → chunkFile (line-bounded chunks) → embed (deterministic toy
//	vector) → store IndexEntry rows → Search(query, k): embed the query,
//	score every chunk by cosine + keyword overlap, return the top-k as
//	ContextItems.
//
// FIDELITY GAP (read this before believing the toy is "how Continue works"):
// upstream Continue chunks code with tree-sitter (core/indexing/chunk/code.ts),
// embeds with a real model (BaseLLM.embed), stores vectors in LanceDB
// (core/indexing/LanceDbIndex.ts), and blends a vector pipeline with SQLite
// full-text search + an optional reranker (core/context/retrieval/). We keep
// the *shape* of that pipeline — chunk, embed, rank, top-k — but every box is a
// dependency-free stand-in so `go test` runs offline with zero network. The
// Embedder interface below is the seam where a real model plugs in.

import (
	"context"
	"math"
)

// IndexEntry — one chunk row in the codebase index. This is the canonical
// curriculum type (mirrors core/index.d.ts Chunk, L37-50): a slice of one file
// addressed by its line range, plus the vector we computed for it. The index
// is just a slice of these; Search ranks them.
type IndexEntry struct {
	Filepath  string    `json:"filepath"`
	StartLine int       `json:"startLine"`
	EndLine   int       `json:"endLine"`
	Content   string    `json:"content"`
	Embedding []float64 `json:"embedding,omitempty"`
}

// Chunk — a file slice *before* it becomes an indexed row (the pre-embedding
// shape). Mirrors upstream's ChunkWithoutID (core/indexing/chunk/basic.ts):
// content + the [startLine,endLine] span it came from. chunkFile yields these;
// Index.Add embeds each one and stores it as an IndexEntry. Keeping the two
// types distinct mirrors upstream's ChunkWithoutID → Chunk promotion and makes
// "what has an embedding yet?" obvious from the type alone.
type Chunk struct {
	Filepath  string `json:"filepath"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Content   string `json:"content"`
}

// ContextItem — a retrieved context snippet, the unit @codebase prepends to the
// prompt (core/index.d.ts ContextItem, L459). Search returns these so the
// output shape matches what s04's context layer already consumes: a display
// Name (basename + line range), a Description, and fenced Content.
type ContextItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	URI         string `json:"uri,omitempty"`
}

// Embedder — the seam where a real embedding model would plug in. Upstream this
// is BaseLLM.embed(chunks []string) [][]float64 calling a provider API; here
// the only implementation is the deterministic, offline toyEmbedder in
// index.go. Search and Index.Add depend on this interface, not on the toy, so
// swapping in a network-backed embedder touches no ranking code.
//
// Embed MUST be deterministic (same text → same vector) and return vectors of a
// fixed dimension, so that cosine similarity is meaningful and tests are stable.
type Embedder interface {
	Embed(text string) []float64
}

// cosine returns the cosine similarity of two equal-length vectors, in [-1, 1]
// (here always ≥ 0 because the toy embedder produces non-negative counts).
// Cosine — not raw dot product — is the right metric because it normalizes for
// length: a long chunk and a short query should match on *direction* (which
// tokens), not magnitude (how many). Returns 0 for a zero vector or a length
// mismatch rather than panicking, so an empty chunk never blows up Search.
func cosine(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// ensure the toy embedder satisfies the seam at compile time.
var _ Embedder = (*toyEmbedder)(nil)

// _ keeps context imported even if a future edit drops its only use; the search
// API takes a ctx so a real (network) embedder can honor cancellation, matching
// every other session's (<-chan / ctx) shape.
var _ = context.Background
