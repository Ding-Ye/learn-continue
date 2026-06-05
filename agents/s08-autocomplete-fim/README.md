# s08 · Autocomplete (fill-in-the-middle) / 自动补全（中间填充）

> A dependency-free slice of [continuedev/continue](https://github.com/continuedev/continue)'s
> tab-autocomplete pipeline: split a file at the cursor into prefix + suffix, wrap
> them in a model's FIM tokens, call a (fake) fill-in-the-middle model, then
> post-process the noisy infill — stop at a bracket, trim the overlap with the
> suffix, drop blanks — into the text actually inserted. All offline, no model.
>
> continue tab 自动补全管道的零依赖切片：在光标处把文件切成 prefix + suffix，用模型的
> FIM token 包起来，调用一个（假的）中间填充模型，再把嘈杂的填充结果后处理 —— 在括号
> 处停止、裁掉与 suffix 的重叠、丢弃空白 —— 成为真正插入光标的文本。全程离线，无模型。

---

## What this teaches / 教什么

**EN** — Why inline completion is *not* a chat turn: the cursor sits in the
*middle* of a file, so the model needs both `prefix` (before) and `suffix`
(after) to infill the gap. We build the four-step core of `CompletionProvider`:
`extractPrefixSuffix(content, line, col)` splits the file at the cursor;
`buildFimPrompt(template, prefix, suffix)` formats the provider-specific
`<PRE>/<SUF>/<MID>` tokens (StarCoder2's `<fim_*>` vs Codestral's `<|fim_*|>`);
a `FimProvider` (our `BaseLLM.streamFim` stand-in) returns the raw completion;
and `postProcess(completion, suffix)` cleans it. The `FimProvider` interface is
the seam where a real FIM model (the `AnthropicProvider` sketch, or Codestral)
plugs in.

**ZH** — 为什么行内补全*不是*一次聊天：光标位于文件*中间*，所以模型需要
`prefix`（前文）和 `suffix`（后文）两边来填补空缺。我们实现 `CompletionProvider`
的四步内核：`extractPrefixSuffix(content, line, col)` 在光标处切分文件；
`buildFimPrompt(template, prefix, suffix)` 拼装各 provider 特有的
`<PRE>/<SUF>/<MID>` token（StarCoder2 的 `<fim_*>` vs Codestral 的 `<|fim_*|>`）；
`FimProvider`（对应 `BaseLLM.streamFim`）返回原始补全；`postProcess(completion,
suffix)` 把它清洗干净。`FimProvider` 接口就是真实 FIM 模型（`AnthropicProvider`
草图，或 Codestral）插入的接缝。

> **Fidelity gap.** Real Continue streams the completion token-by-token through a
> `CompletionStreamer` with a debouncer, an LRU cache, a `BracketMatchingService`,
> snippet retrieval, and a multi-stage `postprocessCompletion`. We keep the
> *shape* (extract → prompt → call → post-process) but the provider is a
> deterministic fake and post-processing is one synchronous pass, so `go test`
> runs with zero network. See the `FIDELITY GAP` note atop `provider.go`.
>
> **保真度差距。** 真实 Continue 通过带 debouncer、LRU 缓存、`BracketMatchingService`、
> 片段检索和多阶段 `postprocessCompletion` 的 `CompletionStreamer` 逐 token 流式补全。
> 我们保留*形状*（提取 → 提示 → 调用 → 后处理），但 provider 是确定性假实现、后处理是
> 一次同步遍历，于是 `go test` 零网络运行。详见 `provider.go` 顶部的 `FIDELITY GAP` 注释。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | Canonical types (`FimRequest`, `FimResult`, `FimTemplate`), the `FimProvider` seam, `AnthropicProvider` (network sketch) + `fakeProvider`, and the real `<fim_*>` / `<|fim_*|>` token tables |
| `autocomplete.go` | `extractPrefixSuffix` / `buildFimPrompt` / `postProcess` (stop-at-bracket, suffix-overlap trim, stop-token strip) + the `Complete` orchestrator |
| `main.go` | CLI: `-line` / `-col` / `-v` — place a cursor, show the split + FIM prompt, print the post-processed completion |
| `autocomplete_test.go` | 9 offline tests (prefix/suffix extraction + clamping, FIM prompt format, stop-at-bracket, suffix-overlap trim, empty completion, stop-token strip, e2e, seam) |
| `testdata/expected.txt` | Expected output *shape* for the demo |

## Run it / 运行

```bash
cd agents/s08-autocomplete-fim

# Complete at the default cursor (mid-file, after `return a `). No API key.
go run .

# Verbose: see the prefix/suffix split and the exact FIM prompt the model gets.
go run . -v

# Move the cursor (0-based line/col):
go run . -line 2 -col 9
```

The `fakeProvider` is deterministic and offline, so the default run is
byte-stable. You'll see `completion: "+ b"` then the file with the infill spliced
in at the cursor — note how the model's runaway tail (`}\n// trailing junk`) is
stripped by post-processing. See `testdata/expected.txt` for the shape.

`fakeProvider` 确定且离线，因此默认运行逐字节稳定。你会看到 `completion: "+ b"`，
随后是把填充拼接进光标处的文件 —— 注意模型跑飞的尾部（`}\n// trailing junk`）被
后处理裁掉了。形态见 `testdata/expected.txt`。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are fully offline — the deterministic `fakeProvider` stands in for the FIM
model, so **no API key and no network** are needed.

测试完全离线 —— 确定性 `fakeProvider` 替代 FIM 模型，**无需 API key、无需网络**。

## Key idea / 核心心智模型

Autocomplete is chat turned inside-out. Chat appends to a conversation; FIM fills
a hole in a document, so the model is conditioned on text from *both sides* of
the cursor at once. That single change cascades: a new wire format (sentinel
tokens framing prefix/suffix/middle), and a mandatory cleanup stage — FIM models
overrun the edit, re-type code that's already in the suffix, and echo their own
stop tokens, none of which you can paste verbatim into a file. `postProcess` is
where a raw infill becomes a *safe insertion*: stop at the structural boundary,
don't duplicate the suffix, never insert blanks.

自动补全是把聊天里外翻转。聊天向对话追加；FIM 填补文档里的洞，所以模型同时被光标
*两侧*的文本所制约。这一处改变会层层连锁：一种新的传输格式（用 sentinel token 框住
prefix/suffix/middle），以及一个必需的清洗阶段 —— FIM 模型会冲过编辑点、重复 suffix
里已有的代码、回显自己的停止 token，没有一样能原样粘进文件。`postProcess` 就是把原始
填充变成*安全插入*的地方：在结构边界停止、不重复 suffix、绝不插入空白。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s08-autocomplete-fim.md`](../../docs/en/s08-autocomplete-fim.md) · [`docs/zh/s08-autocomplete-fim.md`](../../docs/zh/s08-autocomplete-fim.md)
- Upstream excerpt: [`upstream-readings/s08-autocomplete-fim.ts`](../../upstream-readings/s08-autocomplete-fim.ts)
- Real source: `core/autocomplete/CompletionProvider.ts` `provideInlineCompletionItems` (L150); `core/llm/index.ts` `streamFim` (L607); `core/autocomplete/postprocessing/index.ts` `postprocessCompletion` (L92); `core/autocomplete/templating/AutocompleteTemplate.ts` (L38)
