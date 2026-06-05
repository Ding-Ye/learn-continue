# s05 · Codebase indexing & retrieval / 代码库索引与检索

> A dependency-free slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> `@codebase` pipeline: chunk source files, embed each chunk into a toy vector,
> store an index, and retrieve the top-k chunks for a query by cosine + keyword
> ranking — all offline, no model, no vector DB.
>
> continue `@codebase` 管道的零依赖切片：把源文件切块、给每个块算一个玩具向量、
> 建一个索引，再用「余弦 + 关键词」排序为查询取回 top-k 块 —— 全程离线，无模型、
> 无向量数据库。

---

## What this teaches / 教什么

**EN** — How `@codebase` finds relevant code in a big repo without dumping every
file into the prompt. We build the full retrieval pipeline as four small,
swappable pieces: `chunkFile` (line-bounded chunking, our `basicChunker`), a
deterministic `toyEmbedder` (bag-of-words / hashing vector, our stand-in for
`BaseLLM.embed`), an in-memory `Index` (our `LanceDbIndex`), and
`Search(query, k)` that ranks every chunk by `cosine(query, chunk)` plus a
keyword-overlap boost and returns the best k as `ContextItem`s (our
`retrieveContextItemsFromEmbeddings`). The `Embedder` interface is the seam where
a real model plugs in.

**ZH** — `@codebase` 如何在大仓库里找到相关代码、而不是把每个文件都塞进 prompt。
我们把完整的检索管道实现为四个可替换的小件：`chunkFile`（按行切块，对应
`basicChunker`）、确定性的 `toyEmbedder`（词袋 / 哈希向量，对应 `BaseLLM.embed`）、
内存版 `Index`（对应 `LanceDbIndex`），以及 `Search(query, k)` —— 按
`cosine(query, chunk)` 加关键词重叠加权对每个块排序、取最优的 k 个作为
`ContextItem` 返回（对应 `retrieveContextItemsFromEmbeddings`）。`Embedder` 接口
就是真实模型插入的接缝。

> **Fidelity gap.** Real Continue uses tree-sitter chunking, a real embedding
> model, LanceDB for vectors, and SQLite full-text search + an optional reranker.
> We keep the *shape* (chunk → embed → rank → top-k) but every box is a toy so
> `go test` runs with zero network. See the `FIDELITY GAP` note atop `provider.go`.
>
> **保真度差距。** 真实 Continue 用 tree-sitter 切块、真实嵌入模型、LanceDB 存向量、
> SQLite 全文检索 + 可选 reranker。我们保留*形状*（切块 → 嵌入 → 排序 → top-k），
> 但每个盒子都是玩具，于是 `go test` 零网络运行。详见 `provider.go` 顶部的
> `FIDELITY GAP` 注释。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types (`IndexEntry`, `Chunk`, `ContextItem`), the `Embedder` seam, and `cosine()` |
| `index.go` | `chunkFile` / `chunkText`, the `toyEmbedder`, and `Index` with `Add` + `Search(query, k)` |
| `main.go` | CLI: `-dir` / `-query` / `-k` — index a directory and retrieve |
| `index_test.go` | 8 offline tests (chunking, deterministic embed, ranking, keyword boost, k-limit, empty index, e2e) |
| `testdata/expected.txt` | Expected output *shape* for the demo |

## Run it / 运行

```bash
cd agents/s05-codebase-indexing-retrieval

# Index this directory and retrieve the 2 most relevant chunks. No API key.
go run . -dir . -query "cosine similarity ranking search" -k 2

# Point it at any source tree:
go run . -dir ../s01-minimum-chat-loop -query "stream chunks over a channel" -k 3
```

The embedder is deterministic and offline, so the same `-dir` + `-query` always
yields the same ranking. You should see a `indexed N chunks` line on stderr, then
results numbered `1..k`, each `basename (start-end)` (1-based line numbers) with a
fenced body. See `testdata/expected.txt` for the shape.

嵌入器确定且离线，同样的 `-dir` + `-query` 永远给出同样的排序。你会看到 stderr 上
一行 `indexed N chunks`，随后是 `1..k` 编号的结果，每个 `basename (start-end)`
（1 起始行号）带围栏正文。形态见 `testdata/expected.txt`。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are fully offline — `t.TempDir` + the deterministic `toyEmbedder` stand in
for the filesystem and the model, so **no API key and no network** are needed.

测试完全离线 —— `t.TempDir` 与确定性 `toyEmbedder` 替代文件系统与模型，
**无需 API key、无需网络**。

## Key idea / 核心心智模型

An index trades *space at write time* for *speed at read time*: you pay to embed
every chunk once (`Add`), then every query reuses those vectors (`Search`). The
ranking blends two signals — a *vector* score (cosine over the embedding, the
"semantic-ish" part) and a *keyword* score (exact token overlap, the "literal"
part) — which mirrors how real retrieval fuses a vector pipeline with full-text
search. Determinism is non-negotiable: the embedder must give the same vector for
the same text every run, or cosine ranking and tests both become noise.

索引用*写时的空间*换*读时的速度*：每个块只嵌入一次（`Add`），之后每个查询都复用
这些向量（`Search`）。排序融合两路信号 —— *向量*分（嵌入上的余弦，「语义味」那部分）
和*关键词*分（精确 token 重叠，「字面」那部分）—— 这正对应真实检索把向量管道和
全文检索融合起来的做法。确定性不可妥协：同样的文本每次必须给出同样的向量，
否则余弦排序和测试都会变成噪声。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s05-codebase-indexing-retrieval.md`](../../docs/en/s05-codebase-indexing-retrieval.md) · [`docs/zh/s05-codebase-indexing-retrieval.md`](../../docs/zh/s05-codebase-indexing-retrieval.md)
- Upstream excerpt: [`upstream-readings/s05-codebase-indexing-retrieval.ts`](../../upstream-readings/s05-codebase-indexing-retrieval.ts)
- Real source: `core/indexing/CodebaseIndexer.ts` (L48); `core/indexing/chunk/basic.ts` `basicChunker` (L4); `core/context/retrieval/retrieval.ts` `retrieveContextItemsFromEmbeddings` (L11)
