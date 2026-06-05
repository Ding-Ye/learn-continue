---
title: "s09 · Streaming diff & edit apply"
chapter: 9
slug: s09-streaming-diff-edit
est_read_min: 11
---

# s09 · Streaming diff & edit apply

> What this teaches: the streaming line differ behind inline edit — `streamDiffLines` consumes the model's rewrite line by line and emits `DiffLine{same|new|old}` so the IDE renders a live diff; it gets its own chapter because turning a *stream of text* into a *structured, applyable edit* is the payoff of the whole edit pipeline.

---

## Problem

s08 gave us a streaming *producer*: the model emits code line by line (an FIM completion), and we filtered that stream. But autocomplete just inserts text at a cursor — it never has to reconcile new text against existing code. Inline edit does. When you select a function and say "rename this and add a helper", the model streams back the *entire rewritten span*, and the editor must show you, line by line, what changed: which lines are untouched, which were added, which were removed.

The naive approach — wait for the full rewrite, run a batch diff, replace the buffer — is wrong on two counts. It can't render anything until the model finishes (a multi-second blank stare on a long edit), and it forces you to accept the whole thing at once. We need to diff *as the stream arrives*, emitting one decided diff line at a time, so the IDE paints green/red gutters live and lets you accept or reject hunks. That requires a differ that commits to each incoming line using only what it has seen so far.

## Solution

The mental model: a **greedy, online line differ**. Hold the original lines in a working slice. For each incoming rewritten line, ask `matchLine`: does this line appear somewhere ahead in the remaining originals? If yes at offset *k*, then the *k* originals before it were skipped by the model — flush them as `old`, then emit the match as `same` (exact) or as `old`+`new` (only indentation differs). If no match at all, the line is an insertion — emit `new`. When the stream ends, any leftover originals are deletions; if the originals run out first, the rest of the stream is all `new`.

Three design decisions carry the chapter:

1. **Greedy lookahead, not optimal diff.** We resolve each line against the *remaining* originals and never reconsider — that's what makes it streamable. The cost is occasional sub-optimal pairings vs. an offline Myers diff; the upside is the IDE can render before the model finishes.
2. **Old before new, in order.** Within a changed hunk we always emit the removed line before its replacement, and we preserve order within `old` and within `new` separately. Two invariants enforce completeness: `new + same == len(stream)` and `old + same == len(original)`.
3. **`apply` is just the diff, folded.** The `DiffLine` stream already *is* the edit plan. Accepting everything means keep `new`+`same`, drop `old`. No second pass over the file.

## How It Works

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────┐
│ original[]      model stream (<-chan string)              │
│   a               a ─┐                                    │
│   b               x  │  streamDiffLines                   │
│   c               c  │     │ matchLine(line, remaining)   │
│                      ▼     ▼                              │
│            ┌───────────────────────────┐                 │
│   a ──────▶│ same a                     │                 │
│   x ──────▶│ new  x   (no match ahead)  │ ──▶ <-chan      │
│   b ──────▶│ old  b   (skipped → flush) │     DiffLine    │
│   c ──────▶│ same c                     │                 │
│            └───────────────────────────┘                 │
│   apply: keep new+same, drop old  ──▶  a · x · c          │
└──────────────────────────────────────────────────────────┘
```

The core 30-100 lines (excerpt from [`agents/s09-streaming-diff-edit/diff.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s09-streaming-diff-edit/diff.go)):

```go
func streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine {
	out := make(chan DiffLine)
	go func() {
		defer close(out)
		remaining := append([]string(nil), original...) // working copy we shift from

		for newLine := range newLines {
			if len(remaining) == 0 {
				out <- DiffLine{Type: DiffNew, Line: newLine} // past the original → all new
				continue
			}
			m := matchLine(newLine, remaining)
			if m.matchIndex == -1 {
				out <- DiffLine{Type: DiffNew, Line: newLine} // no match ahead → insertion
				continue
			}
			// match at remaining[matchIndex]: originals before it were skipped → old
			for i := 0; i < m.matchIndex; i++ {
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
			}
			if m.isPerfectMatch {
				out <- DiffLine{Type: DiffSame, Line: remaining[0]}
				remaining = remaining[1:]
			} else { // indentation-only change: old original, then new model line
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
				out <- DiffLine{Type: DiffNew, Line: newLine}
			}
		}
		for _, old := range remaining { // stream ended, originals left → deletions
			out <- DiffLine{Type: DiffOld, Line: old}
		}
	}()
	return out
}
```

**Four non-obvious points**:

1. **The working slice is the state machine.** `remaining` shrinks from the front as lines are consumed; `len(remaining) == 0` is the signal that flips the differ into pure-insertion mode for the rest of the stream. There is no other bookkeeping.
2. **A match "ahead" decides a whole deletion hunk.** When `matchIndex == k > 0`, we emit *k* `old` lines in one burst before the matched line. That single lookahead is how a multi-line deletion gets resolved without seeing the future of the stream.
3. **Imperfect match means indentation drift.** `matchLine` returns `isPerfectMatch == false` only when trimmed content is equal but raw lines differ — i.e. just whitespace changed. We emit both the `old` (original indent) and the `new` (model indent) so the user sees the reindentation as a real change.
4. **Two end states, not one.** Stream-done-with-originals-left → flush as `old`. Originals-done-with-stream-left → handled by the `len(remaining)==0` branch inside the loop. Upstream splits these into two explicit `if` blocks after the loop; we fold the second into the loop, same result.

## What Changed (vs. s08)

```diff
- // s08: a filtered stream of completion TEXT — insert at cursor, no reconciliation
- func streamFimFiltered(...) <-chan string {
-     // stop-at-bracket, trim trailing newline, debounce → raw lines out
- }
+ // s09: diff that text stream AGAINST the original → structured DiffLines
+ func streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine {
+     remaining := append([]string(nil), original...)
+     for newLine := range newLines {
+         m := matchLine(newLine, remaining) // same | new | old, decided online
+         // ...emit DiffLine, shift remaining...
+     }
+ }
+ func apply(diffLines <-chan DiffLine) string { /* keep new+same, drop old */ }
```

Semantically: s08's stream was *terminal* — its lines went straight to the buffer at a cursor. s09 makes the stream *relational* — each line is interpreted against existing content, and the output is no longer raw text but a typed `DiffLine` carrying intent (kept / added / removed). That typing is what unlocks the accept/reject UI and the trivial `apply`. The producer side is the same shape as before (a channel of lines); the new work is entirely the differ that sits between the model and the file.

## Try It

```bash
cd agents/s09-streaming-diff-edit

# Diff a built-in original against a streamed rewrite; print the live diff + result.
go run .

# Same, but also echo the before/after blocks to stderr.
go run . -v

# Tests (fully offline — a slice stands in for the model stream).
go test -v ./...
```

Expected output shape:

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

The demo is deterministic, so this is byte-exact (see `testdata/expected.txt`), unlike the LLM-backed chapters. A `+` line is `new`, `-` is `old`, a leading space is `same`.

## Upstream Source Reading

Continue's differ lives in `core/diff/streamDiff.ts`; the line matcher it leans on is `core/diff/util.ts` `matchLine`; and the IDE-facing wrapper that builds prompts and filters the model stream before diffing is `core/edit/streamDiffLines.ts`. Our `diff.go` is a direct port of `streamDiff` + `matchLine`; we skip the prompt/filter plumbing of `streamDiffLines` (that is the part `main.go` shortcuts by feeding a slice).

```upstream:core/diff/streamDiff.ts#L14-L83
export async function* streamDiff(
  oldLines: string[],
  newLines: LineStream,                 // ← our newLines <-chan string
): AsyncGenerator<DiffLine> {
  const oldLinesCopy = [...oldLines];   // ← our `remaining` working slice
  let seenIndentationMistake = false;   // (we drop this; fixed fuzzy rule instead)
  let newLineResult = await newLines.next();

  while (oldLinesCopy.length > 0 && !newLineResult.done) {
    const { matchIndex, isPerfectMatch, newLine } = matchLine(
      newLineResult.value, oldLinesCopy, seenIndentationMistake,
    );
    if (!seenIndentationMistake && newLineResult.value !== newLine)
      seenIndentationMistake = true;

    let type: DiffType;
    const isNewLine = matchIndex === -1;        // -1 → insertion
    if (isNewLine) {
      type = "new";
    } else {
      for (let i = 0; i < matchIndex; i++)      // GREEDY: flush skipped originals
        yield { type: "old", line: oldLinesCopy.shift()! };
      type = isPerfectMatch ? "same" : "old";
    }
    switch (type) {
      case "new":  yield { type, line: newLine }; break;
      case "same": yield { type, line: oldLinesCopy.shift()! }; break;
      case "old":  yield { type, line: oldLinesCopy.shift()! };   // old THEN new
                   yield { type: "new", line: newLine }; break;
    }
    newLineResult = await newLines.next();
  }
  if (newLineResult.done && oldLinesCopy.length > 0)              // EDGE 1: deletes
    for (const oldLine of oldLinesCopy) yield { type: "old", line: oldLine };
  if (!newLineResult.done && oldLinesCopy.length === 0) {         // EDGE 2: appends
    yield { type: "new", line: newLineResult.value };
    for await (const newLine of newLines) yield { type: "new", line: newLine };
  }
}
```

**Reading notes**:

- **The greedy loop is identical.** Upstream's `for (i < matchIndex) shift→old` is our `for i < m.matchIndex { emit old }`; the `same` / `old+new` / `new` switch maps one-to-one. We ported the control flow verbatim.
- **The matcher differs.** Upstream's `matchLine` (util.ts L48-95) ranks by Levenshtein distance with a distance threshold that decays as candidates get further away, plus special-casing for lone `}` brackets. We use trimmed equality — simpler, deterministic, enough to teach the structure.
- **AsyncGenerator vs. channel.** Upstream streams over `LineStream = AsyncGenerator<string>` and `await newLines.next()`; we use `<-chan string` and `range`, the Go idiom established back in s01. Same back-pressure, same one-at-a-time pull.
- **The two edge blocks.** Upstream writes EDGE 1 and EDGE 2 as separate `if`s after the loop. We fold EDGE 2 into the loop (`if len(remaining)==0 { emit new; continue }`) and keep EDGE 1 as the trailing flush — behaviorally identical.
- **What we deliberately keep imperfect.** `seenIndentationMistake` lets upstream get *more* permissive after the first indentation fix. We drop the flag and use one fixed fuzzy rule; it's "correct but less forgiving" on messy reindentation, which keeps the matcher easy to reason about.

**Read further**: start at `core/diff/streamDiff.ts` → `streamDiff`, follow `matchLine` into `core/diff/util.ts` (and `linesMatch` for the edit-distance threshold), then read `core/edit/streamDiffLines.ts` → `streamDiffLines` for the prompt+filter wrapper, and finally `core/diff/myers.ts` for the non-streaming fallback. That trace is the real-source map for s09.

---

**Next**: s10 evolves the tool layer further by routing `tool_use` calls to external MCP servers over a stdio JSON-RPC protocol — tools that live behind a protocol, not just local built-ins.
