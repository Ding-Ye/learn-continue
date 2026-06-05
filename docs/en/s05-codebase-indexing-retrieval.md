---
title: "s05 · Codebase indexing & retrieval"
chapter: 5
slug: s05-codebase-indexing-retrieval
est_read_min: 12
---

# s05 · Codebase indexing & retrieval

> What this teaches: the mechanism behind `@codebase` — chunk the repo, embed it,
> build an index, and retrieve the few most relevant chunks for a query. It gets
> its own chapter because "chunk → embed → rank → top-k" is the shared skeleton
> of all semantic retrieval, and here we build that whole skeleton in pure stdlib.

---

## Problem

s04 gave `@codebase` a context-provider interface, but back then it could only do
a static whole-file read. That's fine for a five-file toy repo; it falls apart on
a real five-thousand-file repo. You can't stuff the entire codebase into the
prompt (it won't fit in the token budget, and it drowns the model), and you can't
make the user hand-pick the one relevant function (not knowing where it is is
exactly why they asked).

So `@codebase` has to answer a *retrieval* question: **given a natural-language
query, find the few snippets most likely to be relevant — without reading every
file.** Upstream answers it with a whole stack of infrastructure: tree-sitter
chunking, a real embedding model, a LanceDB vector store, SQLite full-text
search, an optional reranker. This chapter compresses that stack into four
pure-Go pieces that fit on a screen — keeping its *shape*, dropping its
dependencies.

## Solution

Think of retrieval as a pipeline split into a write half and a read half. **Write
time**: walk the directory → split each file into line-bounded chunks → compute a
vector for each chunk → store as index rows. **Read time**: compute the same kind
of vector for the query → score every chunk → take the top k → format as
`ContextItem`s. The entire point of an index is "pay the embedding cost once at
write time, reuse it on every query".

Three key decisions:

1. **Embedding is a swappable seam, not a hard-wired call.** The `Embedder`
   interface has a single method, `Embed(text) []float64`. Upstream this is
   `BaseLLM.embed` hitting a real model; our only implementation is the offline,
   deterministic `toyEmbedder` (bag-of-words / hashing vector). The ranking code
   depends on the interface, so swapping in a network model touches no ranking
   logic.
2. **Ranking blends two signals.** Cosine over the toy vector alone is too blunt
   to separate near-identical chunks, so we add a small *keyword-overlap* boost on
   top. That's the spirit of how upstream fuses a vector pipeline with full-text
   search — one signal for "semantic-ish", one for "literal hit".
3. **Determinism is non-negotiable.** The same text must yield the same vector
   every run, or cosine ranking and the tests both become noise. That's why we use
   a hand-written stable hash instead of Go's per-process-randomized built-in map
   hashing.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  WRITE (Add / IndexDir)                                        │
│   dir ──walk──▶ file ──chunkFile──▶ []Chunk                    │
│                                  │ embed each chunk            │
│                                  ▼                             │
│                        []IndexEntry{Content, Embedding}        │
│                                  │ store in Index.entries      │
│  ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄│┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ │
│  READ (Search(query, k))         │                             │
│   query ──embed──▶ qVec          ▼                             │
│        for each entry: cosine(qVec, e.Embedding)              │
│                   + keywordWeight · keyword overlap            │
│        ──sort by score──▶ take k ──▶ []ContextItem (fenced)    │
└──────────────────────────────────────────────────────────────┘
```

The core read path (excerpt from [`agents/s05-codebase-indexing-retrieval/index.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/retrieval/retrieval.ts)):

```go
// Add embeds each chunk and stores it as a row — pay at write, reuse at read.
func (ix *Index) Add(chunks []Chunk) {
	for _, c := range chunks {
		ix.entries = append(ix.entries, IndexEntry{
			Filepath:  c.Filepath,
			StartLine: c.StartLine,
			EndLine:   c.EndLine,
			Content:   c.Content,
			Embedding: ix.embedder.Embed(c.Content), // ← the Embedder seam
		})
	}
}

// Search embeds the query, scores each chunk by cosine + keyword overlap, sorts,
// and returns the top-k.
func (ix *Index) Search(ctx context.Context, query string, k int) []ContextItem {
	_ = ctx
	if k <= 0 || len(ix.entries) == 0 {
		return nil // empty index / non-positive k: return nil, never panic
	}

	qVec := ix.embedder.Embed(query)
	qTokens := tokenSet(query)

	ranked := make([]scored, 0, len(ix.entries))
	for _, e := range ix.entries {
		// Two signals: vector-ish (cosine) + literal hit (keyword overlap).
		s := cosine(qVec, e.Embedding) + keywordWeight*keywordScore(qTokens, e.Content)
		ranked = append(ranked, scored{entry: e, score: s})
	}

	// Sort by score desc; break ties by (filepath, startLine) so order is
	// deterministic across runs.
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
		k = len(ranked) // top-k truncation: never index past the slice
	}
	out := make([]ContextItem, 0, k)
	for _, r := range ranked[:k] {
		out = append(out, toContextItem(r.entry)) // fenced + 1-based line numbers
	}
	return out
}
```

**Four non-obvious points**:

1. **Embedding happens in `Add`, not `Search`.** That's the difference between an
   "index" and "rescan everything each time" — each chunk's vector is computed
   once, then reused by every query. Upstream is the same: `CodebaseIndexer`
   embeds in batches in the background and writes to LanceDB.
2. **Cosine, not raw dot product.** Cosine normalizes for vector length: a long
   chunk and a short query should match on *direction* (which tokens), not
   *magnitude* (how many). `cosine()` returns 0 for a zero vector or a length
   mismatch rather than panicking, so an empty chunk never blows up `Search`.
3. **The keyword boost is deliberately small (0.30).** It's there to *sharpen*
   ranking, not *swamp* the cosine signal — one shared token shouldn't dominate.
   This is the minimal version of a vector + full-text fusion.
4. **Tie-breaking makes ranking testable.** With toy embeddings scores collide
   easily; falling back to `(filepath, startLine)` keeps output stable across
   runs, so tests can assert "which chunk ranks first".

## What Changed (vs. s04)

Versus s04 (where `@codebase` was a static whole-file read), s05 replaces it with
an index that actually embeds and ranks:

```diff
 // s04: the context provider reads a whole file and fences it verbatim.
-func (p *CodebaseProvider) GetContextItems(ctx, query string) ([]ContextItem, error) {
-    data, _ := os.ReadFile(p.path)
-    return []ContextItem{{Content: fence(p.path, string(data))}}, nil  // whole file
-}

 // s05: chunk → embed → store; at query time rank by relevance and take only the best.
+type Index struct {
+    embedder Embedder      // ← swappable embedding seam (toy / real model)
+    entries  []IndexEntry  // ← one row = a chunk + its vector
+}
+func (ix *Index) Add(chunks []Chunk)                                    // embed at write
+func (ix *Index) Search(ctx, query string, k int) []ContextItem        // rank top-k at read
```

The semantic difference: s04's provider injects *the file you named*, whole; s05
lets `@codebase` find *which* chunks to inject across *a whole repo it has never
shown you*, by relevance. The two new types — `Chunk` (a file slice before
embedding) and `IndexEntry` (an index row after embedding) — are kept distinct on
purpose, so "has this been embedded yet?" is obvious from the type alone, echoing
upstream's `ChunkWithoutID → Chunk` promotion.

## Try It

```bash
cd agents/s05-codebase-indexing-retrieval

# Index this directory, retrieve the 2 most relevant chunks. No API key, no network.
go run . -dir . -query "cosine similarity ranking search" -k 2

# Point it at any source tree:
go run . -dir ../s01-minimum-chat-loop -query "stream chunks over a channel" -k 3

# Tests: fully offline (t.TempDir + the deterministic toyEmbedder).
GOWORK=off go test -count=1 ./...
```

Expected output shape:

```
$ go run . -dir . -query "cosine similarity ranking search" -k 2
indexed 98 chunks from .
1. provider.go (73-80)
   ```provider.go
// fixed dimension, so that cosine similarity is meaningful and tests are stable.
type Embedder interface {
	Embed(text string) []float64
}
...
   ```
2. index.go (137-144)
   ```index.go
// keywordWeight scales the keyword-overlap boost added on top of cosine. ...
   ```

# The embedder is deterministic & offline → same dir+query always gives the same
# ranking; exit code 0.
# go test → PASS (8 tests, run offline via t.TempDir).
```

## Upstream Source Reading

In Continue, `@codebase` is backed not by one index but *three* cooperating ones:
chunk (split files), embeddings (vectors → LanceDB), and fullTextSearch (SQLite).
`CodebaseIndexer.getIndexesToBuild()` decides which to build from config — the
"index type → constructor" registry below is its heart. We collapse all three
into a single in-memory `Index`: chunking in `chunkFile`, embedding in
`toyEmbedder`, and `Search` fusing the vector score (cosine) with the full-text
half (a keyword score) in one ranking pass.

```upstream:core/indexing/CodebaseIndexer.ts#L148-L197
  protected async getIndexesToBuild(): Promise<CodebaseIndex[]> {
    const { config } = await this.configHandler.loadConfig();
    if (!config) return [];

    const embeddingsModel = config.selectedModelByRole.embed; // ← our Embedder seam
    if (!embeddingsModel) return [];                          //   (we default to a toy)
    // ... ide settings / continueServerClient elided ...

    // Union of the index types any provider declares it depends on (Set dedupes).
    const indexTypesToBuild = new Set(
      config.contextProviders
        .map((provider) => provider.description.dependsOnIndexing)
        .filter((indexType) => Array.isArray(indexType))
        .flat(),
    );

    // The registry: index type → constructor. THREE indexes for one feature.
    const indexTypeToIndexerMapping: Record<ContextIndexingType, () => Promise<CodebaseIndex | null>> = {
      chunk: async () =>
        new ChunkCodebaseIndex(                          // ← our chunkFile / chunkText
          this.ide.readFile.bind(this.ide),
          continueServerClient,
          embeddingsModel.maxEmbeddingChunkSize,         // ← our maxChunkLines (token vs line)
        ),
      codeSnippets: async () => new CodeSnippetsCodebaseIndex(this.ide),
      fullTextSearch: async () => new FullTextSearchCodebaseIndex(), // ← our keyword score
      embeddings: async () => {
        const lanceDbIndex = await LanceDbIndex.create(  // ← our Index.entries (vectors)
          embeddingsModel,
          this.ide.readFile.bind(this.ide),
        );
        return lanceDbIndex;
      },
    };

    const indexes: CodebaseIndex[] = [];
    for (const indexType of indexTypesToBuild) {          // build each declared index
      if (indexType && indexType in indexTypeToIndexerMapping) {
        const index = await indexTypeToIndexerMapping[indexType]();
        if (index) indexes.push(index);
      }
    }
    this.builtIndexes = indexes;
    return indexes;
  }
```

**Reading notes**:

- **Three indexes vs. one**: upstream splits chunk / embeddings / fullTextSearch
  into independent indexes, each with its own storage (LanceDB, SQLite); we fuse
  them into one `Index` slice and blend "vector + keyword" in a single `Search`
  pass. The difference is scale and persistence, not the idea.
- **Token budget vs. line budget**: upstream chunks by `maxEmbeddingChunkSize`
  *tokens* (because an embedding model charges per token); we have no tokenizer
  and chunk by *lines* (`maxChunkLines`). Same goal either way: keep each indexed
  unit small enough to be a precise hit. See `core/indexing/chunk/basic.ts`'s
  `basicChunker` (L4-47) — the direct counterpart to our `chunkText`.
- **Real embeddings vs. a toy vector**: `selectedModelByRole.embed` (a real
  model) is exactly our `Embedder` seam; our only implementation is a
  deterministic bag-of-words hash. It is *not* semantic — "car" and "automobile"
  land in unrelated buckets. That's the cost of being offline and dependency-free,
  and why the `FIDELITY GAP` note exists.
- **Tree-sitter we drop entirely**: upstream's `chunkDocumentWithoutId`
  (chunk.ts L16) first tries the grammar-aware `codeChunker` and only falls back
  to `basicChunker` on failure. We implement just that fallback — it's buildable
  in pure Go and is upstream's own safety net.
- **Something we keep "correct but imperfect" on purpose**: the keyword weight is
  a fixed 0.30 and the vector is surface counts — good enough for a small repo to
  teach ranking, but never competitive with real embeddings + a reranker. That's a
  teaching trade-off, not a bug.

**Read further**: start at `core/indexing/CodebaseIndexer.ts` → `getIndexesToBuild`
(L148), follow `indexFiles` (L554) to see it drive each index in batches; into
`core/indexing/chunk/basic.ts` → `basicChunker` (L4) for chunking; and on the
query side `core/context/retrieval/retrieval.ts` →
`retrieveContextItemsFromEmbeddings` (L11), which picks the top-k, runs the
pipeline, and formats `ContextItem`s. That trace is the real-source map for s05
(which feeds the `@codebase` provider from s04).

---

**Next**: s06 upgrades the chat loop into an *agent* loop — the model emits a
`tool_use` block, we dispatch it, run real code, feed the result back, and
continue. The context retrieval surfaces here can then be acted on by tools.
