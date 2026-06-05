---
title: "s05 · 代码库索引与检索"
chapter: 5
slug: s05-codebase-indexing-retrieval
est_read_min: 12
---

# s05 · 代码库索引与检索

> 教什么：`@codebase` 背后的机制 —— 把代码库切块、嵌入、建索引，再为一句查询取回最相关
> 的几个块。它单独成章，因为「切块 → 嵌入 → 排序 → top-k」是所有语义检索的共同骨架，
> 而我们要用纯标准库把这副骨架完整搭出来。

---

## Problem

s04 给了 `@codebase` 一个上下文提供方接口，但它当时只能做静态的整文件读取。这对一个
五个文件的玩具仓库还行；对一个五千个文件的真实仓库就崩了 —— 你既不能把整个代码库塞进
prompt（token 装不下、也淹没模型），也不能让用户手动挑出那一个相关函数（他们正是因为
不知道在哪才来问的）。

所以 `@codebase` 必须回答一个检索问题：**给定一句自然语言查询，在不读全部文件的前提下，
找出最可能相关的那几段代码。** 上游用一整套基础设施来回答 —— tree-sitter 切块、真实
嵌入模型、LanceDB 向量库、SQLite 全文检索、可选的 reranker。本章把这套基础设施压缩成
四个能放进一屏的纯 Go 小件，保留它的*形状*，砍掉它的依赖。

## Solution

把检索想成一条流水线，写时和读时分两半。**写时**：遍历目录 → 把每个文件切成按行定界的
小块 → 给每块算一个向量 → 存成索引行。**读时**：给查询算同一种向量 → 对每个块打分 →
取分最高的 k 个 → 格式化成 `ContextItem`。索引的全部意义就是「写时付一次嵌入的钱，
读时让每次查询复用」。

三个关键决策：

1. **嵌入是一个可替换的接缝，而不是写死的调用。** `Embedder` 接口只有一个方法
   `Embed(text) []float64`。上游这里是 `BaseLLM.embed` 调真实模型；我们唯一的实现是
   离线确定性的 `toyEmbedder`（词袋 / 哈希向量）。排序代码只依赖接口，所以换成网络模型
   不碰任何排序逻辑。
2. **排序融合两路信号。** 单靠玩具向量的余弦分太钝，分不清近似的块；于是我们在余弦上
   叠一个小的*关键词重叠*加权。这正是上游把向量管道和全文检索融合的精神 —— 一路管
   「语义味」，一路管「字面命中」。
3. **确定性不可妥协。** 同样的文本每次必须给出同样的向量，否则余弦排序和测试都成了噪声。
   这就是为什么我们用一个手写的稳定哈希，而不是 Go 那个每进程随机化的内置 map 哈希。

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  写时 (Add / IndexDir)                                         │
│   目录 ──walk──▶ 文件 ──chunkFile──▶ []Chunk                   │
│                                  │ embed 每个块                 │
│                                  ▼                             │
│                        []IndexEntry{Content, Embedding}        │
│                                  │ 存进 Index.entries          │
│  ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄│┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ │
│  读时 (Search(query, k))         │                             │
│   query ──embed──▶ qVec          ▼                             │
│        对每个 entry: cosine(qVec, e.Embedding)                 │
│                   + keywordWeight · 关键词重叠                  │
│        ──按分排序──▶ 取前 k ──▶ []ContextItem (带围栏 + 行号)  │
└──────────────────────────────────────────────────────────────┘
```

核心读取路径（节选自 [`agents/s05-codebase-indexing-retrieval/index.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/retrieval/retrieval.ts)）：

```go
// Add 把每个块嵌入后存为一行 —— 写时付费、读时复用。
func (ix *Index) Add(chunks []Chunk) {
	for _, c := range chunks {
		ix.entries = append(ix.entries, IndexEntry{
			Filepath:  c.Filepath,
			StartLine: c.StartLine,
			EndLine:   c.EndLine,
			Content:   c.Content,
			Embedding: ix.embedder.Embed(c.Content), // ← Embedder 接缝
		})
	}
}

// Search 给查询算向量，按 cosine + 关键词重叠给每个块打分，排序取 top-k。
func (ix *Index) Search(ctx context.Context, query string, k int) []ContextItem {
	_ = ctx
	if k <= 0 || len(ix.entries) == 0 {
		return nil // 空索引 / 非正 k：返回 nil，绝不 panic
	}

	qVec := ix.embedder.Embed(query)
	qTokens := tokenSet(query)

	ranked := make([]scored, 0, len(ix.entries))
	for _, e := range ix.entries {
		// 两路信号：向量味（余弦）+ 字面命中（关键词重叠）。
		s := cosine(qVec, e.Embedding) + keywordWeight*keywordScore(qTokens, e.Content)
		ranked = append(ranked, scored{entry: e, score: s})
	}

	// 按分降序；同分时用 (filepath, startLine) 破除歧义 —— 让排序跨运行确定。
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
		k = len(ranked) // top-k 截断：永不越界
	}
	out := make([]ContextItem, 0, k)
	for _, r := range ranked[:k] {
		out = append(out, toContextItem(r.entry)) // 围栏 + 1 起始行号
	}
	return out
}
```

**四个非显然之处**：

1. **嵌入发生在 `Add`，不在 `Search`。** 这就是「索引」与「每次都全扫一遍」的区别 ——
   每个块只算一次向量，之后每次查询都复用。上游同理：`CodebaseIndexer` 在后台批量嵌入
   并写进 LanceDB。
2. **余弦而非点积。** 余弦把向量长度归一化：一个长块和一句短查询应当比「方向」（命中哪些
   token），而不是「量级」（命中多少个）。`cosine()` 对零向量或长度不匹配返回 0 而不是
   panic，于是空块不会炸掉 `Search`。
3. **关键词加权特意保持小（0.30）。** 它用来*锐化*排序，而不是*盖过*余弦信号 ——
   一个共有 token 不该统治结果。这是「向量 + 全文」融合的最小版。
4. **同分破除歧义让排序可测。** 玩具嵌入下分数容易撞车；用 `(filepath, startLine)` 兜底
   让输出跨运行稳定，测试才能断言「哪个块排第一」。

## What Changed

相对 s04（`@codebase` 是静态整文件读取），s05 把它换成了一个真正会嵌入和排序的索引：

```diff
 // s04：上下文提供方读整个文件、原样围栏。
-func (p *CodebaseProvider) GetContextItems(ctx, query string) ([]ContextItem, error) {
-    data, _ := os.ReadFile(p.path)
-    return []ContextItem{{Content: fence(p.path, string(data))}}, nil  // 整个文件
-}

 // s05：切块 → 嵌入 → 存；查询时按相关度排序、只取最相关的几块。
+type Index struct {
+    embedder Embedder      // ← 可替换的嵌入接缝（玩具 / 真实模型）
+    entries  []IndexEntry  // ← 每行 = 一个块 + 它的向量
+}
+func (ix *Index) Add(chunks []Chunk)                                    // 写时嵌入
+func (ix *Index) Search(ctx, query string, k int) []ContextItem        // 读时排序 top-k
```

语义上的差别：s04 的提供方把*你点名的那个文件*整段塞进去；s05 让 `@codebase` 能在
*它没读过的整个仓库*里，按相关度找出该塞哪几块。新增的类型 —— `Chunk`（嵌入前的文件切片）
与 `IndexEntry`（嵌入后的索引行）—— 刻意分开，让「这东西嵌入了没有」从类型上一眼可见，
这呼应上游 `ChunkWithoutID → Chunk` 的提升。

## Try It

```bash
cd agents/s05-codebase-indexing-retrieval

# 索引本目录，取回 2 个最相关的块。无需 API key、无网络。
go run . -dir . -query "cosine similarity ranking search" -k 2

# 指向任意源码树：
go run . -dir ../s01-minimum-chat-loop -query "stream chunks over a channel" -k 3

# 测试：完全离线（t.TempDir + 确定性 toyEmbedder）。
GOWORK=off go test -count=1 ./...
```

期望输出形态：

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

# 嵌入器确定且离线 → 同样的 dir+query 永远给同样排序；退出码 0。
# go test → PASS（8 个测试，t.TempDir 离线运行）。
```

## Upstream Source Reading

在 Continue 里，`@codebase` 不是一个索引而是*三个*协作的索引：chunk（切块）、embeddings
（向量 → LanceDB）、fullTextSearch（SQLite 全文）。`CodebaseIndexer.getIndexesToBuild()`
按配置决定建哪几个 —— 下面这段「索引类型 → 构造器」的注册表就是它的核心。我们把这三者
压成一个内存 `Index`：切块在 `chunkFile`，嵌入在 `toyEmbedder`，而 `Search` 在一次排序里
同时融合向量分（余弦）和全文那一半（关键词分）。

```upstream:core/indexing/CodebaseIndexer.ts#L148-L197
  protected async getIndexesToBuild(): Promise<CodebaseIndex[]> {
    const { config } = await this.configHandler.loadConfig();
    if (!config) return [];

    const embeddingsModel = config.selectedModelByRole.embed; // ← 我们的 Embedder 接缝
    if (!embeddingsModel) return [];                          //   （我们默认用玩具）
    // ... ide settings / continueServerClient 省略 ...

    // 把任意 provider 声明依赖的索引类型求并集（Set 去重）。
    const indexTypesToBuild = new Set(
      config.contextProviders
        .map((provider) => provider.description.dependsOnIndexing)
        .filter((indexType) => Array.isArray(indexType))
        .flat(),
    );

    // 注册表：索引类型 → 构造器。一个功能背后是三个索引。
    const indexTypeToIndexerMapping: Record<ContextIndexingType, () => Promise<CodebaseIndex | null>> = {
      chunk: async () =>
        new ChunkCodebaseIndex(                          // ← 我们的 chunkFile / chunkText
          this.ide.readFile.bind(this.ide),
          continueServerClient,
          embeddingsModel.maxEmbeddingChunkSize,         // ← 我们的 maxChunkLines（token vs 行）
        ),
      codeSnippets: async () => new CodeSnippetsCodebaseIndex(this.ide),
      fullTextSearch: async () => new FullTextSearchCodebaseIndex(), // ← 我们的关键词分
      embeddings: async () => {
        const lanceDbIndex = await LanceDbIndex.create(  // ← 我们的 Index.entries（向量）
          embeddingsModel,
          this.ide.readFile.bind(this.ide),
        );
        return lanceDbIndex;
      },
    };

    const indexes: CodebaseIndex[] = [];
    for (const indexType of indexTypesToBuild) {          // 逐个构建声明的索引
      if (indexType && indexType in indexTypeToIndexerMapping) {
        const index = await indexTypeToIndexerMapping[indexType]();
        if (index) indexes.push(index);
      }
    }
    this.builtIndexes = indexes;
    return indexes;
  }
```

**对照阅读要点**：

- **三个索引 vs 一个**：上游把 chunk / embeddings / fullTextSearch 拆成独立索引，各写各的
  存储（LanceDB、SQLite）；我们合成一个 `Index` 切片，并在 `Search` 一次排序里融合「向量 +
  关键词」。差别只是规模与持久化，不是思想。
- **token 预算 vs 行预算**：上游按 `maxEmbeddingChunkSize` 个 *token* 切块（因为嵌入模型按
  token 收费）；我们没有分词器，按*行*切（`maxChunkLines`）。两者的目的一样：让每个索引单元
  小到足够精准。见 `core/indexing/chunk/basic.ts` 的 `basicChunker`（L4-47），那正是我们
  `chunkText` 的直接对照。
- **真实嵌入 vs 玩具向量**：`selectedModelByRole.embed`（真实模型）就是我们的 `Embedder`
  接缝；我们唯一的实现是确定性词袋哈希。它*不语义* —— 「car」和「automobile」落在无关的桶里。
  这是离线、零依赖换来的代价，也是为什么有那条 `FIDELITY GAP` 注释。
- **tree-sitter 我们整段砍掉**：上游 `chunkDocumentWithoutId`（chunk.ts L16）先试用按语法的
  `codeChunker`，失败才退回 `basicChunker`。我们只实现那个 fallback —— 它在纯 Go 里可建、
  且本身就是上游的兜底路径。
- **故意保留的「正确但不完美」**：关键词加权固定 0.30、向量是表面计数 —— 对小仓库够用来教
  排序，但绝不会和真实嵌入 + reranker 比精度。这是教学取舍，不是 bug。

**想读更多**：从 `core/indexing/CodebaseIndexer.ts` 的 `getIndexesToBuild`（L148）入手，
跟 `indexFiles`（L554）看它如何批量驱动每个索引；切块进 `core/indexing/chunk/basic.ts`
的 `basicChunker`（L4）；查询侧进 `core/context/retrieval/retrieval.ts` 的
`retrieveContextItemsFromEmbeddings`（L11），它选 top-k、跑 pipeline、把结果格式化成
`ContextItem`。这条线就是 s05（喂给 s04 的 `@codebase`）的真实代码地图。

---

**下一节预告**：s06 把聊天循环升级成*智能体*循环 —— 模型发出 `tool_use` 块，我们派发它、
执行真实代码、把结果回灌再继续。检索拿到的上下文，从此能被工具进一步行动。
