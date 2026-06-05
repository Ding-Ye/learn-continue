# s09 · Streaming diff & edit apply / 流式 diff 与编辑应用

> A dependency-free slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> edit-apply core: as the model streams a rewritten file line by line, compute a
> live line diff against the original (`same` / `new` / `old`) so the IDE can
> render it incrementally, then `apply` it to materialize the edited file — all
> offline, no model, no diff library.
>
> continue 编辑应用内核的零依赖切片：当模型逐行流式吐出改写后的文件时，对照原文
> 即时算出行级 diff（`same` / `new` / `old`），让 IDE 能增量渲染，再 `apply`
> 还原出编辑后的文件 —— 全程离线，无模型、无 diff 库。

---

## What this teaches / 教什么

**EN** — How an editor shows a *live* diff while the model is still typing the
rewrite, and how that diff applies back to a file. The mechanism is a streaming
line differ: `streamDiffLines(original []string, newLines <-chan string) <-chan
DiffLine`. It pulls one rewritten line at a time and, against the *remaining*
original lines, decides via a greedy lookahead (`matchLine`) whether the line is
unchanged (`same`), inserted (`new`), or a replacement (emit the original as
`old`, then the model's line as `new`) — flushing any skipped originals as `old`
first. `apply` then folds the stream back into the final file by keeping
`new`+`same` and dropping `old`. This ports upstream `streamDiff` +
`matchLine`; the `<-chan string` is our stand-in for upstream's `LineStream`.

**ZH** — 编辑器如何在模型还在打字时就显示*实时* diff，以及该 diff 如何应用回文件。
机制是一个流式行差分器：`streamDiffLines(original []string, newLines <-chan string)
<-chan DiffLine`。它每次拉取一行改写结果，对照*剩余*原文行，用贪心向前看
（`matchLine`）判断这行是未改（`same`）、新增（`new`）、还是替换（先把原行发为
`old`、再把模型行发为 `new`）—— 并先把被跳过的原行冲刷为 `old`。随后 `apply`
把这股流折叠回最终文件：保留 `new`+`same`、丢弃 `old`。这是上游 `streamDiff` +
`matchLine` 的移植；`<-chan string` 是我们对上游 `LineStream` 的替身。

> **Fidelity gap.** Real Continue matches lines with Levenshtein edit distance
> and an indentation-tolerance heuristic (`core/diff/util.ts matchLine`), diffs
> against a *real LLM* line stream, and wraps it (`core/edit/streamDiffLines.ts`)
> with prompt construction, prose/code-fence stripping, and a Myers fallback
> (`core/diff/myers.ts`). We keep the *shape* — match against remaining
> originals, emit `same`/`old`/`new` in order, stream as we go — but the match is
> trimmed equality and the "model" is a channel of strings so `go test` runs
> with zero network. See the `FIDELITY GAP` note atop `provider.go`.
>
> **保真度差距。** 真实 Continue 用 Levenshtein 编辑距离 + 缩进容忍启发式匹配行
> （`core/diff/util.ts matchLine`），对照*真实 LLM* 行流做 diff，并用
> `core/edit/streamDiffLines.ts` 包上 prompt 构造、英文散文/代码围栏剥离与 Myers
> 兜底（`core/diff/myers.ts`）。我们保留*形状* —— 对照剩余原文匹配、按序发
> `same`/`old`/`new`、边走边流 —— 但匹配是去空白相等、"模型"是字符串通道，于是
> `go test` 零网络运行。详见 `provider.go` 顶部的 `FIDELITY GAP` 注释。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types (`DiffType`, `DiffLine`) + the matcher's `matchResult` |
| `diff.go` | `matchLine` (greedy lookahead), `streamDiffLines` (the differ), `apply` (keep new+same), `sliceToChan` helper |
| `main.go` | CLI demo: an original file + a hard-coded rewrite stream → live diff → applied file (`-v` shows before/after) |
| `diff_test.go` | 9 offline tests (all-same, insertion, deletion, replacement, apply, indentation, append, empty-stream, invariants) |
| `testdata/expected.txt` | Exact reproducible output of the demo |

## Run it / 运行

```bash
cd agents/s09-streaming-diff-edit

# Diff a built-in original against a streamed rewrite, print the live diff + result.
go run .

# Also echo the before/after blocks to stderr.
go run . -v
```

The demo is fully deterministic (the "model output" is a hard-coded slice fed
through a channel), so the bytes match `testdata/expected.txt` exactly — no API
key, no network. You should see a `streaming diff:` block with `+`/`-`/` `
gutters, then an `applied result:` block.

本 demo 完全确定（"模型输出"是经通道喂入的硬编码切片），因此字节与
`testdata/expected.txt` 完全一致 —— 无需 API key、无需网络。你会看到一个
`streaming diff:` 块（`+`/`-`/` ` 行槽），随后是 `applied result:` 块。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are fully offline — `sliceToChan` turns a slice into the channel the
differ consumes, standing in for the model stream, so **no API key and no
network** are needed.

测试完全离线 —— `sliceToChan` 把切片变成差分器消费的通道、替代模型流，
**无需 API key、无需网络**。

## Key idea / 核心心智模型

A streaming differ is greedy and *online*: it commits to a decision for each
incoming line using only the past and a lookahead over the remaining originals —
never the future of the stream — which is exactly what lets the IDE paint the
diff while the model is still typing. The price of greed is occasional
sub-optimality (a smarter offline Myers diff might pair lines differently), but
two invariants keep it honest: `new + same == len(newLines)` and `old + same ==
len(original)`, so every line on both sides is accounted for. `apply` is then
trivial — the diff already *is* the edit plan; keeping `new`+`same` and dropping
`old` reconstructs the file.

流式差分器是贪心且*在线*的：对每一行到来的输入，它只用过去 + 对剩余原文的向前看
来做决定 —— 永不依赖流的未来 —— 这正是 IDE 能在模型还在打字时就绘制 diff 的原因。
贪心的代价是偶尔次优（更聪明的离线 Myers diff 可能给出不同的配对），但两条不变量
保证它诚实：`new + same == len(newLines)` 且 `old + same == len(original)`，于是
两侧每一行都有交代。随后 `apply` 平凡至极 —— diff 本身*就是*编辑计划；保留
`new`+`same`、丢弃 `old` 即还原文件。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s09-streaming-diff-edit.md`](../../docs/en/s09-streaming-diff-edit.md) · [`docs/zh/s09-streaming-diff-edit.md`](../../docs/zh/s09-streaming-diff-edit.md)
- Upstream excerpt: [`upstream-readings/s09-streaming-diff-edit.ts`](../../upstream-readings/s09-streaming-diff-edit.ts)
- Real source: `core/diff/streamDiff.ts` `streamDiff` (L14-83); `core/diff/util.ts` `matchLine` (L48-95); `core/edit/streamDiffLines.ts` `streamDiffLines` (L77-199)
