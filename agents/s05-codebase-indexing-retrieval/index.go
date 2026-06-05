package main

// index.go — the chunk → embed → rank pipeline, dependency-free.
//
// Three pieces, in the order the data flows:
//   1. chunkFile     — split a file into line-bounded Chunks (our basicChunker).
//   2. toyEmbedder    — turn text into a deterministic bag-of-words vector
//                       (our stand-in for BaseLLM.embed).
//   3. Index          — Add(chunks) embeds + stores; Search(query,k) ranks by
//                       cosine(query,chunk) + a keyword-overlap boost and
//                       returns the top-k as ContextItems (our LanceDbIndex +
//                       retrieval pipeline, collapsed into one in-memory struct).

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxChunkLines bounds a chunk by line count. Upstream bounds by *token* count
// (basicChunker uses maxChunkSize tokens, since that's what an embedding model
// charges for); we bound by lines because there is no tokenizer here and lines
// are the unit a reader actually navigates. The cap exists for the same reason
// either way: keep each indexed unit small enough to be a precise retrieval hit.
const maxChunkLines = 8

// chunkFile reads a file and splits it into line-bounded chunks. This is the Go
// mirror of core/indexing/chunk/basic.ts `basicChunker`: walk the lines,
// accumulate until the budget is hit, then emit a chunk tagged with its
// [startLine, endLine] span (0-based, inclusive) and start a fresh one.
//
// Differences from upstream, on purpose:
//   - line budget, not token budget (see maxChunkLines);
//   - an all-whitespace file yields zero chunks (upstream's `contents.trim()`
//     guard), so we never index empty noise.
func chunkFile(path string) ([]Chunk, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return chunkText(path, string(data)), nil
}

// chunkText is the pure core of chunkFile, split out so tests can chunk a string
// without touching disk. Everything load-bearing lives here.
func chunkText(path, contents string) []Chunk {
	if strings.TrimSpace(contents) == "" {
		return nil // upstream's `if (contents.trim().length === 0) return;`
	}

	lines := strings.Split(contents, "\n")
	var chunks []Chunk
	start := 0
	var buf []string

	flush := func(end int) {
		// Only emit if the window holds something other than blank lines —
		// keeps the index free of pure-whitespace rows.
		body := strings.Join(buf, "\n")
		if strings.TrimSpace(body) != "" {
			chunks = append(chunks, Chunk{
				Filepath:  path,
				StartLine: start,
				EndLine:   end,
				Content:   body,
			})
		}
		buf = nil
	}

	for i, line := range lines {
		// Boundary BEFORE appending, exactly like basicChunker checks the
		// budget before adding the current line — so a full window is flushed
		// and the current line opens the next one.
		if len(buf) >= maxChunkLines {
			flush(i - 1)
			start = i
		}
		buf = append(buf, line)
	}
	flush(len(lines) - 1) // trailing partial window
	return chunks
}

// ---------------------------------------------------------------- toy embedder

// embedDim is the fixed length of every toy vector. A fixed dimension is what
// makes cosine similarity well-defined: two vectors must live in the same space
// to be compared. We hash each token into one of embedDim buckets, so this is
// the "hashing trick" — a fixed-width vector regardless of vocabulary size.
const embedDim = 256

// toyEmbedder turns text into a deterministic bag-of-words / hashing vector.
// This is the offline stand-in for a real embedding model. It is emphatically
// NOT semantic: "car" and "automobile" land in unrelated buckets because it
// only counts surface tokens. What it *is*: deterministic (same text → same
// vector, every run, every machine), fixed-length, and dependency-free —
// exactly the properties Search and the tests need. The real model plugs in via
// the Embedder seam in provider.go.
type toyEmbedder struct{}

// Embed implements Embedder. It tokenizes, then increments the bucket each token
// hashes into (the hashing trick). The result is an L2-normalizable count
// vector; cosine() handles the normalization at compare time.
func (toyEmbedder) Embed(text string) []float64 {
	vec := make([]float64, embedDim)
	for _, tok := range tokenize(text) {
		vec[hashToken(tok)%embedDim]++
	}
	return vec
}

// hashToken is a tiny deterministic string hash (FNV-1a's recurrence). We avoid
// hash/fnv only to keep the mechanism visible on the page; any stable hash
// works. Determinism is the whole point — Go's built-in map hashing is
// randomized per process and would make embeddings non-reproducible.
func hashToken(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// tokenize lowercases and splits on any non-alphanumeric run. Lowercasing makes
// "Search" and "search" the same token (case-insensitive matching); splitting
// on punctuation means `func Add(` yields [func, add]. Both the embedder and
// the keyword boost share this tokenizer, so "what counts as a word" is defined
// in exactly one place.
func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// ----------------------------------------------------------------------- index

// keywordWeight scales the keyword-overlap boost added on top of cosine. The
// toy embedder is weak at telling near-identical chunks apart, so a small exact
// keyword-match bonus sharpens ranking — the spirit of upstream blending a
// vector pipeline with full-text search (core/context/retrieval/). Kept small
// so semantic-ish cosine still leads and one shared token can't dominate.
const keywordWeight = 0.30

// Index is the in-memory codebase index: a flat slice of embedded chunk rows.
// Upstream this role is split across LanceDbIndex (vectors), a SQLite FTS index,
// and a retrieval pipeline that merges them; we collapse all three into one
// struct so the chunk→embed→rank loop fits on a screen. The embedder is
// injected (the Embedder seam) rather than hard-wired.
type Index struct {
	embedder Embedder
	entries  []IndexEntry
}

// NewIndex builds an empty index over the given embedder. Pass nil to default to
// the offline toyEmbedder — the common case for the demo and tests.
func NewIndex(e Embedder) *Index {
	if e == nil {
		e = toyEmbedder{}
	}
	return &Index{embedder: e}
}

// Add embeds each chunk and appends it as an IndexEntry. This is the write side:
// upstream's CodebaseIndexer.update batches chunks through the embedding
// provider and writes vectors to LanceDB; here we embed inline and append to a
// slice. Embedding at write time (not search time) is the whole point of an
// index — pay the cost once per chunk, reuse it for every query.
func (ix *Index) Add(chunks []Chunk) {
	for _, c := range chunks {
		ix.entries = append(ix.entries, IndexEntry{
			Filepath:  c.Filepath,
			StartLine: c.StartLine,
			EndLine:   c.EndLine,
			Content:   c.Content,
			Embedding: ix.embedder.Embed(c.Content),
		})
	}
}

// IndexDir walks dir, chunks every source file, and Adds the chunks. A thin
// convenience over chunkFile + Add for the CLI. It skips what upstream's
// shouldChunk (core/indexing/chunk/chunk.ts L96) and the walk-ignore logic skip:
// hidden dirs (.git), files with no extension, oversized files, and anything
// that looks binary (a NUL byte in the first bytes). Unreadable entries are
// skipped rather than aborting the whole walk.
func (ix *Index) IndexDir(dir string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries, keep walking
		}
		name := d.Name()
		if d.IsDir() {
			// Skip dot-directories (.git, .idea, ...) — never source to index.
			if name != "." && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !indexableFile(path) {
			return nil
		}
		chunks, cerr := chunkFile(path)
		if cerr != nil {
			return nil // skip files we can't read; not fatal to indexing
		}
		ix.Add(chunks)
		return nil
	})
}

// maxFileBytes caps the file size we'll index. Upstream skips files over 1M
// *characters* (shouldChunk); we use bytes — same intent: don't chunk a giant
// or generated file. Also doubles as a cheap binary guard (compiled binaries
// blow past it) alongside the NUL-byte check below.
const maxFileBytes = 1 << 20 // 1 MiB

// indexableFile decides whether a path is worth chunking: it must have an
// extension (upstream's `baseName.includes(".")`), be under the size cap, and
// not be binary. The binary check reads only a prefix and looks for a NUL byte —
// text files don't contain NUL, compiled binaries do. This keeps the `-dir .`
// demo from indexing its own build artifacts as garbage chunks.
func indexableFile(path string) bool {
	base := filepath.Base(path)
	if !strings.Contains(base, ".") {
		return false // no extension → treat as non-source (Makefile, LICENSE, ...)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 || info.Size() > maxFileBytes {
		return false
	}
	return !looksBinary(path)
}

// looksBinary reports whether the first 512 bytes contain a NUL — a cheap,
// dependency-free heuristic (the same trick `git` and `grep -I` use): text
// almost never contains NUL, binaries routinely do.
func looksBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true // can't read → don't risk indexing junk
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	for _, b := range buf[:n] {
		if b == 0 {
			return true
		}
	}
	return false
}

// Len reports how many chunk rows are indexed (handy for the demo + tests).
func (ix *Index) Len() int { return len(ix.entries) }

// scored pairs an entry with its computed relevance, for sorting.
type scored struct {
	entry IndexEntry
	score float64
}

// Search embeds the query, scores every chunk by cosine(query,chunk) plus a
// keyword-overlap boost, sorts descending, and returns the top-k as
// ContextItems. This is the read side — the Go mirror of
// retrieveContextItemsFromEmbeddings: embed the input, rank, take the best
// nFinal, format. The ctx is accepted for parity with the rest of the
// curriculum (a real embedder would honor cancellation); the toy path ignores
// it.
//
// Returns nil (not a panic) for k <= 0 or an empty index — the empty-index
// guard upstream's pipeline also has.
func (ix *Index) Search(ctx context.Context, query string, k int) []ContextItem {
	_ = ctx
	if k <= 0 || len(ix.entries) == 0 {
		return nil
	}

	qVec := ix.embedder.Embed(query)
	qTokens := tokenSet(query)

	ranked := make([]scored, 0, len(ix.entries))
	for _, e := range ix.entries {
		s := cosine(qVec, e.Embedding) + keywordWeight*keywordScore(qTokens, e.Content)
		ranked = append(ranked, scored{entry: e, score: s})
	}

	// Sort by score desc; break ties by (filepath, startLine) so the order is
	// deterministic across runs even when scores collide — tests rely on this.
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].entry.Filepath != ranked[j].entry.Filepath {
			return ranked[i].entry.Filepath < ranked[j].entry.Filepath
		}
		return ranked[i].entry.StartLine < ranked[j].entry.StartLine
	})

	if k > len(ranked) {
		k = len(ranked) // top-k truncation; never index past the slice
	}
	out := make([]ContextItem, 0, k)
	for _, r := range ranked[:k] {
		out = append(out, toContextItem(r.entry))
	}
	return out
}

// keywordScore is the fraction of the query's distinct tokens that appear in the
// chunk, in [0,1]. Normalizing by query size (not raw count) keeps the boost
// comparable across queries of different lengths and bounded, so it sharpens —
// rather than swamps — the cosine signal it's added to.
func keywordScore(queryTokens map[string]bool, content string) float64 {
	if len(queryTokens) == 0 {
		return 0
	}
	have := tokenSet(content)
	hits := 0
	for t := range queryTokens {
		if have[t] {
			hits++
		}
	}
	return float64(hits) / float64(len(queryTokens))
}

// tokenSet is the set of distinct tokens in s (de-duplicated tokenize).
func tokenSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, t := range tokenize(s) {
		set[t] = true
	}
	return set
}

// toContextItem renders an IndexEntry the way the retrieval pipeline does
// (core/context/retrieval/retrieval.ts): Name = "basename (start-end)" with
// 1-based, human-readable line numbers; Content fenced under the relative path.
// This is the exact shape s04's @codebase provider already prepends to a prompt.
func toContextItem(e IndexEntry) ContextItem {
	base := filepath.Base(e.Filepath)
	return ContextItem{
		Name:        fmt.Sprintf("%s (%d-%d)", base, e.StartLine+1, e.EndLine+1),
		Description: e.Filepath,
		Content:     fmt.Sprintf("```%s\n%s\n```", e.Filepath, e.Content),
		URI:         e.Filepath,
	}
}
