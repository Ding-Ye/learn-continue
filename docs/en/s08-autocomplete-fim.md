---
title: "s08 · Autocomplete (fill-in-the-middle)"
chapter: 8
slug: s08-autocomplete-fim
est_read_min: 12
---

# s08 · Autocomplete (fill-in-the-middle)

> What this teaches: the mechanism behind tab autocomplete — fill-in-the-middle
> (FIM). The cursor sits in the *middle* of a file, so the model is fed both the
> prefix and the suffix and asked to infill the gap. It gets its own chapter
> because this is the first non-chat LLM mode: a different wire format (sentinel
> tokens) and a mandatory post-processing stage, not the plain text echo of chat.

---

## Problem

Through s07 every LLM call was a chat turn: a list of messages in, a stream of
text out, appended to the conversation. Inline completion breaks that model. When
you press Tab mid-line, the model has to write code that fits *between* what you
already typed and what comes after the cursor — closing the call you opened,
respecting the `}` three lines down. A chat prompt that only sees the text *before*
the cursor would happily re-declare a function that already exists below it.

So autocomplete needs a fundamentally different shape. First, the input is a
*pair*: `prefix` (everything before the cursor) and `suffix` (everything after),
not a message list. Second, FIM models are trained with special sentinel tokens
that frame those two halves, and each model family disagrees on the exact tokens.
Third — and this is the part chat never needed — the raw output is unusable as-is:
FIM models overrun the edit, re-type lines that are already in the suffix, and
echo their own stop tokens. You cannot splice that into a file. This chapter
builds the extract → prompt → call → **clean** pipeline that makes a raw infill
safe to insert.

## Solution

Think of autocomplete as chat turned inside-out, wrapped in two transforms. The
**front** transform splits the document at the cursor into `(prefix, suffix)` and
frames them in the model's FIM tokens. The model infills the middle. The **back**
transform — the one with no chat equivalent — scrubs the infill into a safe
insertion. The provider in between is just an `LLM` with a different method
(`streamFim` instead of `streamChat`).

Three key decisions:

1. **Prefix/suffix is the unit, and the cursor is `(line, col)`.**
   `extractPrefixSuffix(content, line, col)` cuts the file at a 0-based cursor:
   the cursor's line is split at `col`, the head joins the prefix, the tail joins
   the suffix. Out-of-range cursors clamp, never panic — an editor can hand us a
   stale position.
2. **The FIM template is provider-specific data, not a hard-coded string.**
   `FimTemplate` carries the `<PRE>/<SUF>/<MID>` tokens and the stop list;
   StarCoder2 uses `<fim_*>` and Codestral uses `<|fim_*|>`. `buildFimPrompt`
   formats whichever the chosen provider reports, so a new model is a new table
   entry, not a new code path.
3. **Post-processing is mandatory and order-sensitive.**
   `postProcess(completion, suffix)` runs four steps in order: strip leaked stop
   tokens, stop at the bracket that balances the prefix's scope, trim the tail
   that overlaps the suffix, reject blanks. Skip any of them and you insert
   garbage.

## How It Works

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
│        │   1 strip stop tokens                                 │
│        │   2 stopAtBracket   3 trimSuffixOverlap   4 ¬blank    │
│        ▼                                                       │
│   "+ b"  ──▶ inserted at the cursor                            │
└──────────────────────────────────────────────────────────────┘
```

The core post-processing pass (excerpt from [`agents/s08-autocomplete-fim/autocomplete.go`](https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/autocomplete/postprocessing/index.ts)):

```go
func postProcess(completion, suffix string) string {
	// 1. Strip any stop/sentinel tokens the model leaked, cutting at the earliest
	//    one so nothing after a stop token survives.
	for _, stop := range fimStopTokens {
		if i := strings.Index(completion, stop); i >= 0 {
			completion = completion[:i]
		}
	}

	// 2. Stop at the closing bracket that balances the prefix's scope — the model
	//    happily runs past the edit into the enclosing block; drop that tail.
	completion = stopAtBracket(completion)

	// 3. Trim the tail that overlaps the suffix, so we never insert code that is
	//    already after the cursor (the model loves to re-type the next line).
	completion = trimSuffixOverlap(completion, suffix)

	// 4. Reject blank / whitespace-only completions — nothing to insert.
	if strings.TrimSpace(completion) == "" {
		return ""
	}
	return completion
}

// stopAtBracket keeps brackets opened *inside* the completion balanced, but cuts
// at the first closer with no matching opener inside it — that closer belongs to
// the prefix's scope, so it ends the infill.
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
				return completion[:i+len(string(r))] // keep it, stop here
			}
		}
	}
	return completion
}
```

**Four non-obvious points**:

1. **Order is load-bearing.** Stop tokens are stripped *first* (so a leaked
   `<|endoftext|>` can't smuggle in a fake bracket), brackets *before* suffix
   overlap (so the runaway tail is gone before we compare against the suffix),
   blank-check *last* (because the earlier steps can empty the string). Reorder
   them and edge cases leak.
2. **`stopAtBracket` only counts brackets opened inside the completion.** The
   first `)`/`]`/`}` with no opener *inside the infill* is the one that closes
   something from the prefix's scope — that's the natural end of the edit. We keep
   that closer (it finishes the construct) and drop everything after.
3. **Suffix-overlap is matched on the trimmed first non-empty line.** Matching the
   raw suffix (with its leading newline + indentation) is too brittle; the model's
   duplication is almost always of the immediate next *code*, so we compare
   whitespace-trimmed and cut the longest overlapping tail.
4. **The provider is the only thing that changes vs. chat.** `FimProvider` is a
   one-method interface, the FIM twin of s02's `LLM`; everything around it is pure
   string transforms with no I/O, which is exactly why the whole pipeline is
   trivially testable offline.

## What Changed (vs. s07)

s07 (and every chapter before it) called the model through a chat-shaped
interface: messages in, text out. s08 introduces the *first non-chat mode* —
a separate provider method that takes a prefix/suffix pair, plus a cleanup stage
chat never needed:

```diff
 // s01-s07: the LLM interface is chat-shaped — messages in, a stream of text out.
-type LLM interface {
-    StreamChat(ctx, messages []Message, tools []ToolSchema) (<-chan StreamChunk, error)
-}

 // s08: a parallel FIM provider — prefix/suffix in, raw infill out, then cleaned.
+type FimProvider interface {
+    FimTemplate() FimTemplate                              // <PRE>/<SUF>/<MID> tokens
+    FIM(ctx, req FimRequest) (FimResult, error)           // req = {Prefix, Suffix}
+}
+func extractPrefixSuffix(content string, line, col int) (prefix, suffix string)
+func buildFimPrompt(t FimTemplate, prefix, suffix string) string
+func postProcess(completion, suffix string) string        // ← no chat equivalent
```

The semantic difference is the direction of the model's job. Chat *continues* a
conversation, so its output is appended verbatim. FIM *fills a hole in a
document*, so its output is conditioned on text from both sides of the cursor and
must be reconciled with what's already there before it can be inserted — hence
`postProcess`. The completion is never appended raw; it's always cleaned against
the suffix first.

## Try It

```bash
cd agents/s08-autocomplete-fim

# Complete at the default cursor (mid-file, just after `return a `). No API key.
go run .

# Verbose: see the prefix/suffix split and the exact FIM prompt the model gets.
go run . -v

# Move the cursor (0-based line/col):
go run . -line 2 -col 9

# Tests: fully offline (the deterministic fakeProvider stands in for the model).
GOWORK=off go test -count=1 ./...
```

Expected output shape:

```
$ go run .
completion: "+ b"
── result ──
func add(a, b int) int {
	// sum the two operands
	return a + b
}

# The fake model returns a messy infill ("+ b\n}\n// trailing junk"); post-
# processing stops at the bracket and trims the runaway tail, leaving just "+ b".
# go test → PASS (9 tests, offline).
```

## Upstream Source Reading

In Continue, tab autocomplete is `CompletionProvider.provideInlineCompletionItems`.
The excerpt below is its heart: `renderPromptWithTokenLimit` produces the FIM
prompt plus the `prefix`/`suffix` (it internally calls `constructInitialPrefixSuffix`,
the cursor cut our `extractPrefixSuffix` ports), the completion is streamed, and
then — the step with no chat equivalent — `postprocessCompletion` cleans the raw
infill. We keep that four-beat core (extract → prompt → call → post-process) and
drop the cache, debouncer, snippet retrieval, and logging that surround it.

```upstream:core/autocomplete/CompletionProvider.ts#L210-L267
const { prompt, prefix, suffix, completionOptions } =
  renderPromptWithTokenLimit({          // ← our buildFimPrompt + the cursor split
    snippetPayload, workspaceDirs, helper, llm,
  });

// Completion
let completion: string | undefined = "";
const cache = await this.getCache();
const cachedCompletion = helper.options.useCache  // ← we drop the cache (a perf
  ? await cache.get(helper.prunedPrefix)          //   layer, not the idea)
  : undefined;
let cacheHit = false;
if (cachedCompletion) {
  cacheHit = true;
  completion = cachedCompletion;
} else {
  const multiline =
    !helper.options.transform || shouldCompleteMultiline(helper);

  // streamCompletionWithFilters wraps BaseLLM.streamFim and pipes the deltas
  // through stream transforms (stopAtLines, bracket filter…). Our FimProvider.FIM
  // returns the whole string; postProcess folds the filters into one pass.
  const completionStream =
    this.completionStreamer.streamCompletionWithFilters(
      token, llm, prefix, suffix, prompt, multiline, completionOptions, helper,
    );

  for await (const update of completionStream) {  // ← stream → our single string
    completion += update;
  }

  if (token.aborted) {                             // ← don't postprocess if aborted
    return undefined;                              //   (our ctx.Err() check)
  }

  // THE CLEANUP STEP — turns a noisy infill into a safe insertion (our postProcess).
  const processedCompletion = helper.options.transform
    ? postprocessCompletion({
        completion,
        prefix: helper.prunedPrefix,
        suffix: helper.prunedSuffix,            // ← suffix in, so cleanup can de-dup
        llm,                                    //   against what follows the cursor
      })
    : completion;

  completion = processedCompletion;
}

if (!completion) {       // ← empty completion → no suggestion (our "" return)
  return undefined;
}
```

**Reading notes**:

- **Prefix/suffix is hidden inside `renderPromptWithTokenLimit`**: upstream
  computes the cursor split in `constructInitialPrefixSuffix`
  (`core/autocomplete/templating/constructPrefixSuffix.ts` L12) via
  `getRangeInString`, then prunes both halves to a token budget. We surface the
  cut as a standalone `extractPrefixSuffix` and skip the token pruning (no
  tokenizer offline).
- **Streaming vs. a buffered string**: `streamCompletionWithFilters` wraps
  `BaseLLM.streamFim` (`core/llm/index.ts` L607) and yields deltas through stream
  transforms *as they arrive* (so the bracket/line filters can stop the stream
  early). Our `FimProvider.FIM` returns the whole completion and `postProcess`
  folds those filters into one synchronous pass — same result, no backpressure.
- **The FIM token frame is per-model**: the `prompt` here was built from an
  `AutocompleteTemplate` (`templating/AutocompleteTemplate.ts` L38) — StarCoder2's
  `<fim_*>` vs Codestral's `<|fim_*|>`. Our `FimTemplate` table copies both, and
  `buildFimPrompt` formats whichever the provider reports.
- **`postprocessCompletion` is a guard chain we trim**: upstream rejects blanks,
  line-above repeats, and extreme repetition, then applies per-model fixups
  (codestral leading space, gemini `<|file_separator|>`, granite prefix echo).
  We keep the universal moves — strip stop tokens, stop at bracket, trim suffix
  overlap, reject blank — and drop the model-specific branches.
- **Something we keep "correct but imperfect" on purpose**: `trimSuffixOverlap`
  matches only the first non-empty suffix line and `stopAtBracket` is single-pass.
  That's enough to teach "don't duplicate the suffix, don't run past the scope",
  but it won't catch every multi-line duplication a real reranker-backed pipeline
  would. A teaching trade-off, not a bug.

**Read further**: start at `core/autocomplete/CompletionProvider.ts` →
`provideInlineCompletionItems` (L150), follow `renderPromptWithTokenLimit` into
`core/autocomplete/templating/constructPrefixSuffix.ts` →
`constructInitialPrefixSuffix` (L12) and `templating/AutocompleteTemplate.ts`
(L38) for the FIM frame; into `core/llm/index.ts` → `streamFim` (L607) for the
model call; and `core/autocomplete/postprocessing/index.ts` →
`postprocessCompletion` (L92) for the cleanup. That trace is the real-source map
for s08 — the first non-chat LLM mode, after the chat providers of s01/s02.

---

**Next**: s09 takes the model's output in another direction — when the model
rewrites code, `streamDiff` turns old lines + a stream of new lines into a
line-by-line diff you can apply incrementally.
