// Source: core/indexing/CodebaseIndexer.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/indexing/CodebaseIndexer.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// `@codebase` is backed by THREE cooperating indexes, not one: a chunk index
// (split files into pieces), a vector index (embed each chunk → LanceDB), and a
// full-text-search index (SQLite). CodebaseIndexer.getIndexesToBuild() decides
// which to build from config, then indexFiles() drives each one over a batch of
// files. Our Go s05 collapses all three into a single in-memory `Index`: chunk
// in chunkFile, embed in toyEmbedder, and Search blends the vector score
// (cosine) with a keyword score — the FTS half — in one ranking pass.

// =====================  core/indexing/CodebaseIndexer.ts  L148-L197  =========
// getIndexesToBuild: build only the index types the configured context
// providers declare they `dependsOnIndexing` (e.g. @codebase → chunk +
// fullTextSearch + embeddings). The mapping below is the heart of it.
protected async getIndexesToBuild(): Promise<CodebaseIndex[]> {
  const { config } = await this.configHandler.loadConfig();
  if (!config) return [];

  const embeddingsModel = config.selectedModelByRole.embed; // ← our Embedder seam
  if (!embeddingsModel) return [];                           //   (we default to a toy)
  // ... ide settings / continueServerClient elided ...

  // Union of index types any provider needs — deduped via a Set.
  const indexTypesToBuild = new Set(
    config.contextProviders
      .map((provider) => provider.description.dependsOnIndexing)
      .filter((indexType) => Array.isArray(indexType))
      .flat(),
  );

  // The registry: index type → constructor. THREE indexes for one feature.
  const indexTypeToIndexerMapping: Record<ContextIndexingType, () => Promise<CodebaseIndex | null>> = {
    chunk: async () =>
      new ChunkCodebaseIndex(                       // ← our chunkFile / chunkText
        this.ide.readFile.bind(this.ide),
        continueServerClient,
        embeddingsModel.maxEmbeddingChunkSize,      // ← our maxChunkLines (token vs line)
      ),
    codeSnippets: async () => new CodeSnippetsCodebaseIndex(this.ide),
    fullTextSearch: async () => new FullTextSearchCodebaseIndex(), // ← our keyword score
    embeddings: async () => {
      const lanceDbIndex = await LanceDbIndex.create( // ← our Index.entries (vectors)
        embeddingsModel,
        this.ide.readFile.bind(this.ide),
      );
      return lanceDbIndex;
    },
  };

  const indexes: CodebaseIndex[] = [];
  for (const indexType of indexTypesToBuild) {       // build each declared index
    if (indexType && indexType in indexTypeToIndexerMapping) {
      const index = await indexTypeToIndexerMapping[indexType]();
      if (index) indexes.push(index);
    }
  }
  this.builtIndexes = indexes;
  return indexes;
}
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// THE CHUNKER  (core/indexing/chunk/basic.ts L4-47) — what our chunkText mirrors
// ---------------------------------------------------------------------------
// basicChunker is the fallback used when tree-sitter has no grammar for a file
// (we use it as our ONLY chunker). Note the budget check happens BEFORE
// appending the current line — we copy that ordering exactly.
//
//   export async function* basicChunker(contents, maxChunkSize) {
//     if (contents.trim().length === 0) return;        // ← our trim guard
//     let chunkContent = "", chunkTokens = 0, startLine = 0, currLine = 0;
//     // ... per-line token counts (we have no tokenizer → count lines) ...
//     for (const lt of lineTokens) {
//       if (chunkTokens + lt.tokenCount > maxChunkSize - 5) {  // ← budget BEFORE append
//         yield { content: chunkContent, startLine, endLine: currLine - 1 };
//         chunkContent = ""; chunkTokens = 0; startLine = currLine;
//       }
//       chunkContent += `${lt.line}\n`; chunkTokens += lt.tokenCount + 1;
//       currLine++;
//     }
//     yield { content: chunkContent, startLine, endLine: currLine - 1 };  // ← trailing window
//   }

// ---------------------------------------------------------------------------
// THE QUERY SIDE  (core/context/retrieval/retrieval.ts L11-130) — our Search
// ---------------------------------------------------------------------------
// retrieveContextItemsFromEmbeddings: pick nFinal (top-k), run a pipeline
// (reranker or not), and map results to ContextItems fenced under their path
// with 1-based line numbers — the exact shape our toContextItem produces:
//
//   name: `${baseName} (${r.startLine + 1}-${r.endLine + 1})`,   // ← 1-based!
//   content: `\`\`\`${relativePathOrBasename}\n${r.content}\n\`\`\``,

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/indexing/CodebaseIndexer.ts → getIndexesToBuild (L148)   — this excerpt:
//      the chunk/fts/embeddings registry. Then indexFiles (L554) drives them.
// 2. core/indexing/chunk/basic.ts → basicChunker (L4)
//      — line-by-line chunking; our chunkText is a direct port (lines, not tokens).
//      Then core/indexing/chunk/chunk.ts → chunkDocumentWithoutId (L16) for the
//      tree-sitter-vs-basic dispatch we skip.
// 3. core/indexing/LanceDbIndex.ts
//      — where embeddings are actually stored/queried (our Index.entries slice).
// 4. core/context/retrieval/retrieval.ts → retrieveContextItemsFromEmbeddings (L11)
//      — the CONSUMER: choose top-k, run the pipeline, format ContextItems.
//      Then pipelines/NoRerankerRetrievalPipeline.ts for the FTS+vector merge
//      that our cosine + keyword blend stands in for.
//
// That trace is the real-source map for s05 (and feeds the @codebase provider
// from s04).
