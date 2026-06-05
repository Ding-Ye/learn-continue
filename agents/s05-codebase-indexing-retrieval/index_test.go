package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTempFile drops content into a fresh temp dir and returns the path.
// Using t.TempDir keeps every test hermetic — no shared fixtures on disk, auto
// cleaned up by the test runner.
func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// (1) chunkFile splits a file into multiple line-bounded chunks whose
// [startLine,endLine] spans are contiguous, 0-based, and cover every line.
func TestChunkFile_SplitsByLineBudget(t *testing.T) {
	// 20 lines with maxChunkLines=8 → ceil(20/8) = 3 chunks (8 + 8 + 4).
	var b strings.Builder
	for i := 0; i < 20; i++ {
		b.WriteString("line ")
		b.WriteByte(byte('a' + i)) // distinct, non-blank content per line
		b.WriteByte('\n')
	}
	path := writeTempFile(t, "many.go", b.String())

	chunks, err := chunkFile(path)
	if err != nil {
		t.Fatalf("chunkFile: %v", err)
	}
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}

	// First chunk must start at line 0; spans must be contiguous (next.start ==
	// prev.end+1) so no line is dropped or double-counted.
	if chunks[0].StartLine != 0 {
		t.Fatalf("first chunk StartLine = %d, want 0", chunks[0].StartLine)
	}
	for i := 1; i < len(chunks); i++ {
		if chunks[i].StartLine != chunks[i-1].EndLine+1 {
			t.Fatalf("chunk %d StartLine = %d, want %d (contiguous)",
				i, chunks[i].StartLine, chunks[i-1].EndLine+1)
		}
	}
	// Each chunk honors the line budget.
	for i, c := range chunks {
		got := strings.Count(c.Content, "\n") + 1
		if got > maxChunkLines {
			t.Fatalf("chunk %d has %d lines, exceeds budget %d", i, got, maxChunkLines)
		}
	}
}

// (1b) an all-whitespace file produces zero chunks (the trim guard), so we
// never index empty noise.
func TestChunkText_EmptyYieldsNoChunks(t *testing.T) {
	if got := chunkText("blank.go", "   \n\n\t\n"); got != nil {
		t.Fatalf("whitespace-only file produced %d chunks, want 0", len(got))
	}
}

// (2) the embedder is deterministic (same text → identical vector) and produces
// fixed-length vectors — the two properties cosine ranking depends on.
func TestEmbed_DeterministicAndFixedLength(t *testing.T) {
	e := toyEmbedder{}
	const text = "func Search(query string) []ContextItem"

	v1 := e.Embed(text)
	v2 := e.Embed(text)

	if len(v1) != embedDim {
		t.Fatalf("vector length = %d, want %d", len(v1), embedDim)
	}
	if len(v1) != len(v2) {
		t.Fatalf("two embeds gave different lengths %d vs %d", len(v1), len(v2))
	}
	for i := range v1 {
		if v1[i] != v2[i] {
			t.Fatalf("embed not deterministic at bucket %d: %v vs %v", i, v1[i], v2[i])
		}
	}
	// Different text must (in general) give a different vector — sanity that the
	// embedder isn't a constant function.
	if other := e.Embed("totally unrelated words here"); equalVec(v1, other) {
		t.Fatal("distinct texts produced identical vectors")
	}
}

// (3) Search ranks the chunk that actually contains the query terms ABOVE an
// unrelated chunk — the core retrieval guarantee.
func TestSearch_RanksRelevantChunkFirst(t *testing.T) {
	ix := NewIndex(nil)
	ix.Add([]Chunk{
		{Filepath: "db.go", StartLine: 0, EndLine: 2,
			Content: "func connectDatabase(dsn string) *sql.DB {\n\treturn open(dsn)\n}"},
		{Filepath: "math.go", StartLine: 0, EndLine: 2,
			Content: "func cosineSimilarity(a, b []float64) float64 {\n\treturn dot(a, b)\n}"},
		{Filepath: "http.go", StartLine: 0, EndLine: 2,
			Content: "func serveHTTP(w http.ResponseWriter, r *http.Request) {\n\tfmt.Fprint(w)\n}"},
	})

	items := ix.Search(context.Background(), "cosine similarity float64", 3)
	if len(items) == 0 {
		t.Fatal("Search returned no items")
	}
	if !strings.HasPrefix(items[0].Name, "math.go") {
		t.Fatalf("top result = %q, want the cosine chunk (math.go) first", items[0].Name)
	}
}

// (4) the keyword boost lifts an exact-term chunk above one the toy embedder
// would otherwise rank similarly. We compare scores directly so the boost's
// effect is unambiguous, then confirm it flips the final ranking.
func TestSearch_KeywordBoost(t *testing.T) {
	ix := NewIndex(nil)
	// Two chunks of similar size/shape; only one literally mentions "rerank".
	exact := Chunk{Filepath: "rank.go", StartLine: 0, EndLine: 1,
		Content: "func rerank(query string, chunks []Chunk) []float64 { return scores }"}
	other := Chunk{Filepath: "util.go", StartLine: 0, EndLine: 1,
		Content: "func helper(value string, items []Thing) []float64 { return values }"}
	ix.Add([]Chunk{exact, other})

	items := ix.Search(context.Background(), "rerank", 2)
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	if !strings.HasPrefix(items[0].Name, "rank.go") {
		t.Fatalf("keyword boost failed: top = %q, want rank.go (contains 'rerank')", items[0].Name)
	}

	// And prove the boost is what did it: with the query token present, the
	// exact chunk's combined score must beat the other's.
	qTokens := tokenSet("rerank")
	exactScore := keywordWeight * keywordScore(qTokens, exact.Content)
	otherScore := keywordWeight * keywordScore(qTokens, other.Content)
	if exactScore <= otherScore {
		t.Fatalf("keyword boost = %.3f, want > other %.3f", exactScore, otherScore)
	}
}

// (5) k limits the number of results returned, and never panics when k exceeds
// the index size.
func TestSearch_KLimitsResults(t *testing.T) {
	ix := NewIndex(nil)
	for i := 0; i < 5; i++ {
		ix.Add([]Chunk{{
			Filepath:  "f.go",
			StartLine: i * 10,
			EndLine:   i*10 + 1,
			Content:   "func handler" + string(rune('A'+i)) + "() { doWork() }",
		}})
	}

	if got := ix.Search(context.Background(), "handler work", 2); len(got) != 2 {
		t.Fatalf("k=2 returned %d items, want 2", len(got))
	}
	// k larger than the index → clamp to index size, no panic, no padding.
	if got := ix.Search(context.Background(), "handler work", 99); len(got) != 5 {
		t.Fatalf("k=99 over 5 chunks returned %d items, want 5", len(got))
	}
}

// (6) an empty index (and a non-positive k) returns no results and does not
// panic — the edge guard the upstream pipeline also has.
func TestSearch_EmptyIndexAndZeroK(t *testing.T) {
	empty := NewIndex(nil)
	if got := empty.Search(context.Background(), "anything", 5); got != nil {
		t.Fatalf("empty index returned %d items, want nil", len(got))
	}

	nonEmpty := NewIndex(nil)
	nonEmpty.Add([]Chunk{{Filepath: "a.go", Content: "func a() {}"}})
	if got := nonEmpty.Search(context.Background(), "a", 0); got != nil {
		t.Fatalf("k=0 returned %d items, want nil", len(got))
	}
}

// (7) end-to-end through the filesystem: index a temp dir, retrieve, and confirm
// the returned ContextItem is fenced under its path with 1-based line numbers
// (the shape s04's @codebase provider consumes).
func TestIndexDir_EndToEnd(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "alpha.go"), "package alpha\n\nfunc Greet() string {\n\treturn \"hi\"\n}\n")
	mustWrite(t, filepath.Join(dir, "beta.go"), "package beta\n\nfunc Sum(a, b int) int {\n\treturn a + b\n}\n")

	ix := NewIndex(nil)
	if err := ix.IndexDir(dir); err != nil {
		t.Fatalf("IndexDir: %v", err)
	}
	if ix.Len() == 0 {
		t.Fatal("IndexDir indexed 0 chunks")
	}

	items := ix.Search(context.Background(), "Sum int add", 1)
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	top := items[0]
	if !strings.HasPrefix(top.Name, "beta.go (1-") {
		t.Fatalf("Name = %q, want it to start with 1-based line range for beta.go", top.Name)
	}
	if !strings.HasPrefix(top.Content, "```") || !strings.Contains(top.Content, "func Sum") {
		t.Fatalf("Content not a fenced block containing the match: %q", top.Content)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func equalVec(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
