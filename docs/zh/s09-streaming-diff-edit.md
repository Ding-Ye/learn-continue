---
title: "s09 · 流式 diff 与编辑应用"
chapter: 9
slug: s09-streaming-diff-edit
est_read_min: 11
---

# s09 · 流式 diff 与编辑应用

> 教什么：内联编辑背后的流式行差分器 —— `streamDiffLines` 逐行消费模型的改写、发出 `DiffLine{same|new|old}`，让 IDE 渲染实时 diff；它单独成章，是因为把一股*文本流*变成*结构化、可应用的编辑*正是整条编辑管道的收益所在。

---

## Problem

s08 给了我们一个流式*生产者*：模型逐行吐出代码（一次 FIM 补全），我们对那股流做过滤。但自动补全只是在光标处插入文本 —— 它从不需要把新文本和已有代码做调和。内联编辑则必须。当你选中一个函数说「重命名它并加个 helper」，模型会流式返回*整段改写后的代码*，而编辑器必须逐行告诉你改了什么：哪些行没动、哪些是新增、哪些被删除。

朴素做法 —— 等整段改写完、跑一次批量 diff、替换缓冲区 —— 在两点上是错的。它在模型结束前什么都渲染不出来（长编辑时是数秒的空白凝视），而且逼你一次性接受全部。我们需要*在流到达时就 diff*，每次发出一行已决定的 diff 行，让 IDE 实时绘制绿/红行槽、并允许你逐块接受或拒绝。这要求一个差分器：对每一行到来的输入，只用它至今所见就做出决定。

## Solution

心智模型：一个**贪心、在线的行差分器**。把原文行放进一个工作切片。对每一行到来的改写行，问 `matchLine`：这行是否出现在剩余原文的某个靠前位置？若在偏移 *k* 处命中，那么它之前的 *k* 行原文被模型跳过了 —— 把它们冲刷为 `old`，再把命中行发为 `same`（精确）或发为 `old`+`new`（仅缩进不同）。若完全无命中，这行是插入 —— 发 `new`。流结束时，剩下的原文都是删除；若原文先耗尽，流的余下部分全是 `new`。

三个设计决策撑起本章：

1. **贪心向前看，而非最优 diff。** 我们对照*剩余*原文解析每一行、且从不回头 —— 这正是它可流式的原因。代价是相对离线 Myers diff 偶有次优配对；好处是 IDE 能在模型结束前就渲染。
2. **old 在 new 之前，且保序。** 在一个变更块内我们总是先发被删行、再发它的替换行，并分别在 `old` 内、`new` 内保持顺序。两条不变量保证完整：`new + same == len(流)` 且 `old + same == len(原文)`。
3. **`apply` 不过是把 diff 折叠。** 这股 `DiffLine` 流本身*就是*编辑计划。接受全部即「保留 `new`+`same`、丢弃 `old`」。无需再扫一遍文件。

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────┐
│ original[]      模型流 (<-chan string)                    │
│   a               a ─┐                                    │
│   b               x  │  streamDiffLines                   │
│   c               c  │     │ matchLine(line, remaining)   │
│                      ▼     ▼                              │
│            ┌───────────────────────────┐                 │
│   a ──────▶│ same a                     │                 │
│   x ──────▶│ new  x   (前方无命中)       │ ──▶ <-chan      │
│   b ──────▶│ old  b   (被跳过 → 冲刷)    │     DiffLine    │
│   c ──────▶│ same c                     │                 │
│            └───────────────────────────┘                 │
│   apply: 保留 new+same, 丢弃 old  ──▶  a · x · c          │
└──────────────────────────────────────────────────────────┘
```

核心 30-100 行（节选自 [`agents/s09-streaming-diff-edit/diff.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s09-streaming-diff-edit/diff.go)）：

```go
func streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine {
	out := make(chan DiffLine)
	go func() {
		defer close(out)
		remaining := append([]string(nil), original...) // 我们从前端 shift 的工作副本

		for newLine := range newLines {
			if len(remaining) == 0 {
				out <- DiffLine{Type: DiffNew, Line: newLine} // 越过原文 → 全是 new
				continue
			}
			m := matchLine(newLine, remaining)
			if m.matchIndex == -1 {
				out <- DiffLine{Type: DiffNew, Line: newLine} // 前方无命中 → 插入
				continue
			}
			// remaining[matchIndex] 命中：它之前的原文被跳过 → old
			for i := 0; i < m.matchIndex; i++ {
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
			}
			if m.isPerfectMatch {
				out <- DiffLine{Type: DiffSame, Line: remaining[0]}
				remaining = remaining[1:]
			} else { // 仅缩进变化：先发原行 old，再发模型行 new
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
				out <- DiffLine{Type: DiffNew, Line: newLine}
			}
		}
		for _, old := range remaining { // 流结束、原文有剩 → 删除
			out <- DiffLine{Type: DiffOld, Line: old}
		}
	}()
	return out
}
```

**四个非显然之处**：

1. **工作切片就是状态机。** `remaining` 随行被消费而从前端收缩；`len(remaining) == 0` 这个信号把差分器对流的余下部分翻转进纯插入模式。再无其他簿记。
2. **「前方」的命中决定整个删除块。** 当 `matchIndex == k > 0`，我们在命中行之前一次性发出 *k* 个 `old` 行。正是这一次向前看，让多行删除在看不到流的未来时也能被解析。
3. **非精确命中意味着缩进漂移。** `matchLine` 仅在去空白内容相等但原始行不同（即只有空白变了）时返回 `isPerfectMatch == false`。我们同时发 `old`（原缩进）与 `new`（模型缩进），让用户把重新缩进看成一个真实变更。
4. **两个终止态，而非一个。** 流结束-原文有剩 → 冲刷为 `old`。原文耗尽-流仍在 → 由循环内的 `len(remaining)==0` 分支处理。上游把这两者写成循环后的两个显式 `if`；我们把第二个折进循环，结果相同。

## What Changed

```diff
- // s08：补全 TEXT 的过滤流 —— 在光标插入，无需调和
- func streamFimFiltered(...) <-chan string {
-     // 遇括号停止、裁掉尾换行、防抖 → 吐出原始行
- }
+ // s09：把那股文本流对照原文 DIFF → 结构化的 DiffLine
+ func streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine {
+     remaining := append([]string(nil), original...)
+     for newLine := range newLines {
+         m := matchLine(newLine, remaining) // same | new | old，在线决定
+         // ...发出 DiffLine，shift remaining...
+     }
+ }
+ func apply(diffLines <-chan DiffLine) string { /* 保留 new+same，丢弃 old */ }
```

语义上：s08 的流是*终端的* —— 它的行直接进到光标处的缓冲区。s09 让这股流变成*关系性的* —— 每一行都对照已有内容来解释，输出不再是原始文本，而是携带意图（保留 / 新增 / 删除）的带类型 `DiffLine`。正是这种带类型，解锁了接受/拒绝的 UI 与平凡的 `apply`。生产者侧形状与之前相同（一个行的通道）；新增的工作完全是夹在模型与文件之间的那个差分器。

## Try It

```bash
cd agents/s09-streaming-diff-edit

# 把内建原文对照流式改写做 diff；打印实时 diff + 结果。
go run .

# 同上，但额外把 before/after 块回显到 stderr。
go run . -v

# 测试（完全离线 —— 用切片替代模型流）。
go test -v ./...
```

期望输出形态：

```
streaming diff:
  package greet

  func Hello(name string) string {
+ 	return "Hello, " + name + "!"
- 	return "Hi " + name
  }
+
+ func Goodbye(name string) string {
...
applied result:
package greet
...
```

本 demo 是确定的，所以这是逐字节精确的（见 `testdata/expected.txt`），不像 LLM 驱动的章节。`+` 行是 `new`，`-` 是 `old`，行首空格是 `same`。

## Upstream Source Reading

Continue 的差分器在 `core/diff/streamDiff.ts`；它依赖的行匹配器是 `core/diff/util.ts` 的 `matchLine`；面向 IDE、在 diff 前构造 prompt 并过滤模型流的包装层是 `core/edit/streamDiffLines.ts`。我们的 `diff.go` 是 `streamDiff` + `matchLine` 的直接移植；我们跳过 `streamDiffLines` 的 prompt/过滤管道（那正是 `main.go` 用喂入切片来抄近路的部分）。

```upstream:core/diff/streamDiff.ts#L14-L83
export async function* streamDiff(
  oldLines: string[],
  newLines: LineStream,                 // ← 我们的 newLines <-chan string
): AsyncGenerator<DiffLine> {
  const oldLinesCopy = [...oldLines];   // ← 我们的 `remaining` 工作切片
  let seenIndentationMistake = false;   // （我们丢弃它；改用固定模糊规则）
  let newLineResult = await newLines.next();

  while (oldLinesCopy.length > 0 && !newLineResult.done) {
    const { matchIndex, isPerfectMatch, newLine } = matchLine(
      newLineResult.value, oldLinesCopy, seenIndentationMistake,
    );
    if (!seenIndentationMistake && newLineResult.value !== newLine)
      seenIndentationMistake = true;

    let type: DiffType;
    const isNewLine = matchIndex === -1;        // -1 → 插入
    if (isNewLine) {
      type = "new";
    } else {
      for (let i = 0; i < matchIndex; i++)      // 贪心：冲刷被跳过的原文
        yield { type: "old", line: oldLinesCopy.shift()! };
      type = isPerfectMatch ? "same" : "old";
    }
    switch (type) {
      case "new":  yield { type, line: newLine }; break;
      case "same": yield { type, line: oldLinesCopy.shift()! }; break;
      case "old":  yield { type, line: oldLinesCopy.shift()! };   // 先 old 后 new
                   yield { type: "new", line: newLine }; break;
    }
    newLineResult = await newLines.next();
  }
  if (newLineResult.done && oldLinesCopy.length > 0)              // 边界 1：删除
    for (const oldLine of oldLinesCopy) yield { type: "old", line: oldLine };
  if (!newLineResult.done && oldLinesCopy.length === 0) {         // 边界 2：追加
    yield { type: "new", line: newLineResult.value };
    for await (const newLine of newLines) yield { type: "new", line: newLine };
  }
}
```

**对照阅读要点**：

- **贪心循环完全一致。** 上游的 `for (i < matchIndex) shift→old` 就是我们的 `for i < m.matchIndex { emit old }`；`same` / `old+new` / `new` 的 switch 一一对应。我们逐字移植了控制流。
- **匹配器不同。** 上游 `matchLine`（util.ts L48-95）按 Levenshtein 距离排序，阈值随候选越远而衰减，并对孤立的 `}` 括号做特判。我们用去空白相等 —— 更简单、确定，足以讲清结构。
- **AsyncGenerator vs 通道。** 上游在 `LineStream = AsyncGenerator<string>` 上流式并 `await newLines.next()`；我们用 `<-chan string` 与 `range`，这是 s01 就立下的 Go 习惯。同样的背压、同样的每次一行拉取。
- **两个边界块。** 上游把边界 1 与边界 2 写成循环后的两个独立 `if`。我们把边界 2 折进循环（`if len(remaining)==0 { emit new; continue }`），把边界 1 留作收尾冲刷 —— 行为完全一致。
- **我们故意保留的不完美。** `seenIndentationMistake` 让上游在第一次缩进修正后变得*更*宽松。我们丢弃这个标志、用一条固定模糊规则；它在凌乱的重新缩进上「正确但不那么宽容」，换来匹配器易于推理。

**想读更多**：从 `core/diff/streamDiff.ts` 的 `streamDiff` 入手，跟着 `matchLine` 进 `core/diff/util.ts`（以及 `linesMatch` 看编辑距离阈值），再读 `core/edit/streamDiffLines.ts` 的 `streamDiffLines` 看 prompt+过滤包装层，最后读 `core/diff/myers.ts` 的非流式兜底。这条线就是 s09 的真实代码地图。

---

**下一节预告**：s10 把工具层进一步演化 —— 通过 stdio JSON-RPC 协议把 `tool_use` 调用路由到外部 MCP 服务器，让工具活在协议之后、而不只是本地内建。
