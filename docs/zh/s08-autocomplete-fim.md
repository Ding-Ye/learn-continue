---
title: "s08 · 自动补全（中间填充）"
chapter: 8
slug: s08-autocomplete-fim
est_read_min: 12
---

# s08 · 自动补全（中间填充）

> 教什么：tab 自动补全背后的机制 —— 中间填充（FIM）。光标位于文件*中间*，所以模型
> 同时拿到 prefix 和 suffix，被要求填补空缺。它单独成章，因为这是第一个非聊天的 LLM
> 模式：一种不同的传输格式（sentinel token）加一个必需的后处理阶段，而非聊天那样原样
> 回显文本。

---

## Problem / 问题

到 s07 为止，每次 LLM 调用都是一次聊天：传入消息列表，流出文本，追加到对话。行内补全
打破了这个模型。当你在行中间按下 Tab，模型必须写出契合你*已输入内容*与*光标之后内容*
之间的代码 —— 闭合你打开的调用、尊重三行之下的那个 `}`。一个只看到光标*之前*文本的
聊天 prompt，会兴高采烈地重新声明一个其实已经存在于下方的函数。

所以自动补全需要一个根本不同的形状。第一，输入是一个*对*：`prefix`（光标之前的一切）
和 `suffix`（光标之后的一切），而非消息列表。第二，FIM 模型用特殊的 sentinel token
训练来框住这两半，而每个模型家族对确切的 token 各执一词。第三 —— 也是聊天从不需要的
部分 —— 原始输出无法直接使用：FIM 模型会冲过编辑点、重打已在 suffix 里的行、回显自己
的停止 token。你没法把那个拼进文件。本章构建提取 → 提示 → 调用 → **清洗**的管道，
把原始填充变成可安全插入的东西。

## Solution / 解决方案

把自动补全想成里外翻转的聊天，外面包着两个变换。**前**变换在光标处把文档切成
`(prefix, suffix)`，再用模型的 FIM token 框住它们。模型填充中间。**后**变换 ——
那个没有聊天对应物的 —— 把填充结果擦洗成安全的插入。夹在中间的 provider 不过是一个
带不同方法的 `LLM`（`streamFim` 而非 `streamChat`）。

三个关键决策：

1. **prefix/suffix 是单位，光标是 `(line, col)`。** `extractPrefixSuffix(content,
   line, col)` 在 0 起始的光标处切分文件：光标所在行在 `col` 处一分为二，头部并入
   prefix，尾部并入 suffix。越界的光标会被夹紧，绝不 panic —— 编辑器可能递给我们一个
   过期位置。
2. **FIM 模板是各 provider 特有的数据，不是硬编码字符串。** `FimTemplate` 携带
   `<PRE>/<SUF>/<MID>` token 和停止列表；StarCoder2 用 `<fim_*>`，Codestral 用
   `<|fim_*|>`。`buildFimPrompt` 按所选 provider 上报的格式来拼装，于是新模型只是
   新增一条表项，而非新增一条代码路径。
3. **后处理是必需的且对顺序敏感。** `postProcess(completion, suffix)` 按序跑四步：
   剥离泄漏的停止 token、在闭合 prefix 作用域的括号处停止、裁掉与 suffix 重叠的尾部、
   拒绝空白。漏掉任何一步你都会插入垃圾。

## How It Works / 工作原理

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  content + cursor(line,col)                                    │
│        │ extractPrefixSuffix                                   │
│        ▼                                                       │
│   prefix ──┐                          ┌── suffix              │
│            │ buildFimPrompt(template) │                        │
│            ▼                          │                        │
│   <PRE>prefix<SUF>suffix<MID> ────────┘                        │
│        │ FimProvider.FIM  (≙ BaseLLM.streamFim)               │
│        ▼                                                       │
│   raw completion  "+ b\n}\n// junk"                            │
│        │ postProcess(completion, suffix)                       │
│        │   1 剥离停止 token                                    │
│        │   2 stopAtBracket   3 trimSuffixOverlap   4 ¬空白     │
│        ▼                                                       │
│   "+ b"  ──▶ 插入到光标处                                      │
└──────────────────────────────────────────────────────────────┘
```

核心后处理遍历（节选自 [`agents/s08-autocomplete-fim/autocomplete.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/autocomplete/postprocessing/index.ts)）：

```go
func postProcess(completion, suffix string) string {
	// 1. 剥离模型泄漏的任何停止/sentinel token，在最早出现处切断，
	//    使停止 token 之后的内容无一幸存。
	for _, stop := range fimStopTokens {
		if i := strings.Index(completion, stop); i >= 0 {
			completion = completion[:i]
		}
	}

	// 2. 在闭合 prefix 作用域的括号处停止 —— 模型会兴高采烈地冲过编辑点进入
	//    外层块；丢掉那个尾巴。
	completion = stopAtBracket(completion)

	// 3. 裁掉与 suffix 重叠的尾部，使我们绝不插入已经在光标之后的代码
	//    （模型最爱重打下一行）。
	completion = trimSuffixOverlap(completion, suffix)

	// 4. 拒绝空白 / 纯空白补全 —— 没什么可插入的。
	if strings.TrimSpace(completion) == "" {
		return ""
	}
	return completion
}

// stopAtBracket 让补全*内部*打开的括号保持配平，但在第一个内部无配对开括号的
// 闭括号处切断 —— 那个闭括号属于 prefix 的作用域，于是它结束了填充。
func stopAtBracket(completion string) string {
	depth := map[rune]int{}
	openerFor := map[rune]rune{')': '(', ']': '[', '}': '{'}
	for i, r := range completion {
		switch r {
		case '(', '[', '{':
			depth[r]++
		case ')', ']', '}':
			if opener := openerFor[r]; depth[opener] > 0 {
				depth[opener]--
			} else {
				return completion[:i+len(string(r))] // 保留它，在此停止
			}
		}
	}
	return completion
}
```

**四个非显然之处**：

1. **顺序是承重的。** 停止 token *最先*剥离（这样泄漏的 `<|endoftext|>` 没法夹带一个
   假括号进来），括号*先于* suffix 重叠（这样跑飞的尾巴在我们与 suffix 比对前已经没了），
   空白检查*最后*（因为前面几步可能把字符串清空）。一旦重排，边界 case 就会漏出来。
2. **`stopAtBracket` 只数补全内部打开的括号。** 第一个在*填充内部*没有开括号的
   `)`/`]`/`}`，正是闭合 prefix 作用域里某物的那个 —— 这就是编辑的自然终点。我们保留
   那个闭括号（它完成了这个构造）并丢掉其后的一切。
3. **suffix 重叠按裁剪后的首个非空行来匹配。** 匹配原始 suffix（带它前导的换行 + 缩进）
   太脆；模型的重复几乎总是紧邻的下一段*代码*，所以我们去空白后比较，并裁掉最长的重叠尾部。
4. **相对聊天唯一改变的就是 provider。** `FimProvider` 是一个单方法接口，是 s02 的
   `LLM` 的 FIM 双胞胎；它周围的一切都是无 I/O 的纯字符串变换 —— 这恰恰是为什么整条
   管道离线就能轻松测试。

## What Changed / 与 s07 的变化

s07（以及它之前的每一章）都通过聊天形状的接口调用模型：消息进，文本出。s08 引入了
*第一个非聊天模式* —— 一个接收 prefix/suffix 对的独立 provider 方法，外加一个聊天从不
需要的清洗阶段：

```diff
 // s01-s07：LLM 接口是聊天形状的 —— 消息进，一串文本出。
-type LLM interface {
-    StreamChat(ctx, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
-}

 // s08：一个并列的 FIM provider —— prefix/suffix 进，原始填充出，然后清洗。
+type FimProvider interface {
+    FimTemplate() FimTemplate                              // <PRE>/<SUF>/<MID> token
+    FIM(ctx, req FimRequest) (FimResult, error)           // req = {Prefix, Suffix}
+}
+func extractPrefixSuffix(content string, line, col int) (prefix, suffix string)
+func buildFimPrompt(t FimTemplate, prefix, suffix string) string
+func postProcess(completion, suffix string) string        // ← 没有聊天对应物
```

语义上的差别在于模型任务的方向。聊天*延续*一段对话，所以它的输出原样追加。FIM *填补
文档里的洞*，所以它的输出被光标两侧的文本所制约，必须先与已有内容调和才能插入 ——
这就是 `postProcess` 的由来。补全永远不会原样追加；它总是先针对 suffix 清洗。

## Try It / 动手试一试

```bash
cd agents/s08-autocomplete-fim

# 在默认光标处补全（文件中间，紧接 `return a ` 之后）。无需 API key。
go run .

# 详细模式：看到 prefix/suffix 切分与模型收到的确切 FIM prompt。
go run . -v

# 移动光标（0 起始的 line/col）：
go run . -line 2 -col 9

# 测试：完全离线（确定性 fakeProvider 替代模型）。
GOWORK=off go test -count=1 ./...
```

期望输出形态：

```
$ go run .
completion: "+ b"
── result ──
func add(a, b int) int {
	// sum the two operands
	return a + b
}

# 假模型返回一个嘈杂的填充（"+ b\n}\n// trailing junk"）；后处理在括号处停止、
# 裁掉跑飞的尾巴，只剩 "+ b"。
# go test → PASS（9 个测试，离线）。
```

## Upstream Source Reading / 上游源码阅读

在 Continue 里，tab 自动补全是 `CompletionProvider.provideInlineCompletionItems`。
下面的节选是它的核心：`renderPromptWithTokenLimit` 产出 FIM prompt 以及
`prefix`/`suffix`（它内部调用 `constructInitialPrefixSuffix`，即我们
`extractPrefixSuffix` 所移植的光标切分），随后流式获取补全，再 —— 那个没有聊天对应物
的步骤 —— 由 `postprocessCompletion` 清洗原始填充。我们保留这四拍内核（提取 → 提示 →
调用 → 后处理），丢掉环绕它的缓存、debouncer、片段检索与日志。

```upstream:core/autocomplete/CompletionProvider.ts#L210-L267
const { prompt, prefix, suffix, completionOptions } =
  renderPromptWithTokenLimit({          // ← 我们的 buildFimPrompt + 光标切分
    snippetPayload, workspaceDirs, helper, llm,
  });

// Completion
let completion: string | undefined = "";
const cache = await this.getCache();
const cachedCompletion = helper.options.useCache  // ← 我们整个丢掉缓存（一个性能
  ? await cache.get(helper.prunedPrefix)          //   层，不是核心思想）
  : undefined;
let cacheHit = false;
if (cachedCompletion) {
  cacheHit = true;
  completion = cachedCompletion;
} else {
  const multiline =
    !helper.options.transform || shouldCompleteMultiline(helper);

  // streamCompletionWithFilters 包住 BaseLLM.streamFim，并把 delta 通过流变换
  //（stopAtLines、括号过滤…）输送。我们的 FimProvider.FIM 返回整个字符串；
  // postProcess 把这些过滤折叠成一次遍历。
  const completionStream =
    this.completionStreamer.streamCompletionWithFilters(
      token, llm, prefix, suffix, prompt, multiline, completionOptions, helper,
    );

  for await (const update of completionStream) {  // ← 流 → 我们的单个字符串
    completion += update;
  }

  if (token.aborted) {                             // ← 中止则不后处理
    return undefined;                              //   （我们的 ctx.Err() 检查）
  }

  // 清洗步骤 —— 把嘈杂的填充变成安全的插入（我们的 postProcess）。
  const processedCompletion = helper.options.transform
    ? postprocessCompletion({
        completion,
        prefix: helper.prunedPrefix,
        suffix: helper.prunedSuffix,            // ← suffix 传进来，使清洗能针对
        llm,                                    //   光标之后的内容去重
      })
    : completion;

  completion = processedCompletion;
}

if (!completion) {       // ← 空补全 → 无建议（我们的 "" 返回）
  return undefined;
}
```

**对照阅读要点**：

- **prefix/suffix 藏在 `renderPromptWithTokenLimit` 里面**：上游在
  `constructInitialPrefixSuffix`（`core/autocomplete/templating/constructPrefixSuffix.ts`
  L12）里用 `getRangeInString` 算出光标切分，然后把两半各自裁剪到一个 token 预算。我们
  把这个切分独立成 `extractPrefixSuffix`，并跳过 token 裁剪（离线无 tokenizer）。
- **流式 vs 缓冲字符串**：`streamCompletionWithFilters` 包住 `BaseLLM.streamFim`
  （`core/llm/index.ts` L607），把 delta *边到达边*通过流变换 yield（这样括号/行过滤
  能提前停掉流）。我们的 `FimProvider.FIM` 返回整个补全，`postProcess` 把那些过滤折叠
  成一次同步遍历 —— 结果相同，无背压。
- **FIM token 框是按模型而定的**：这里的 `prompt` 由一个 `AutocompleteTemplate`
  （`templating/AutocompleteTemplate.ts` L38）构建 —— StarCoder2 的 `<fim_*>` vs
  Codestral 的 `<|fim_*|>`。我们的 `FimTemplate` 表把两者都抄了过来，`buildFimPrompt`
  按 provider 上报的格式拼装。
- **`postprocessCompletion` 是一条我们精简过的守卫链**：上游拒绝空白、上一行的重复、
  以及极端重复，然后施加各模型的修补（codestral 前导空格、gemini `<|file_separator|>`、
  granite 前缀回显）。我们保留通用动作 —— 剥离停止 token、括号处停止、裁掉 suffix
  重叠、拒绝空白 —— 丢掉那些模型特定分支。
- **一个我们故意保留的「正确但不完美」设计**：`trimSuffixOverlap` 只匹配首个非空 suffix
  行，`stopAtBracket` 是单趟的。这足以教会「别重复 suffix、别冲出作用域」，但它不会捕捉
  真实的 reranker 支撑管道能捕捉的每一种多行重复。这是教学取舍，不是 bug。

**想读更多**：从 `core/autocomplete/CompletionProvider.ts` 的
`provideInlineCompletionItems`（L150）入手，跟着 `renderPromptWithTokenLimit` 进
`core/autocomplete/templating/constructPrefixSuffix.ts` 的
`constructInitialPrefixSuffix`（L12）与 `templating/AutocompleteTemplate.ts`
（L38）看 FIM 框；进 `core/llm/index.ts` 的 `streamFim`（L607）看模型调用；最后读
`core/autocomplete/postprocessing/index.ts` 的 `postprocessCompletion`（L92）看清洗。
这条线就是 s08 的真实代码地图 —— 第一个非聊天 LLM 模式，承接 s01/s02 的聊天 provider。

---

**下一节预告**：s09 把模型输出引向另一个方向 —— 当模型重写代码时，`streamDiff` 把旧行
加一条新行流变成可逐行增量应用的 diff。
