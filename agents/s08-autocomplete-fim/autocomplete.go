package main

// autocomplete.go — the three pure functions at the heart of FIM autocomplete,
// plus the orchestrator that wires them to a provider. No I/O, no goroutines:
// every step is a deterministic string transform so the pipeline is trivially
// testable.
//
//	extractPrefixSuffix  cursor (line,col) → (prefix, suffix)   [the split]
//	buildFimPrompt       template + prefix + suffix → prompt    [the wire format]
//	postProcess          raw completion + suffix → clean text   [the cleanup]
//	Complete             orchestrates all three around a FimProvider

import (
	"context"
	"strings"
)

// extractPrefixSuffix splits file content at a cursor into the text *before* the
// cursor (prefix) and the text *after* it (suffix). This is the move that makes
// autocomplete different from chat: the model sees both sides of the gap.
//
// line and col are 0-based (line 0 is the first line; col 0 is before the first
// character on that line). The cursor's own line is cut at col: everything up to
// col joins the prefix, everything from col joins the suffix. Out-of-range
// inputs are clamped, never panic — an editor can report a stale cursor.
//
// Upstream the equivalent is constructInitialPrefixSuffix
// (core/autocomplete/templating/constructPrefixSuffix.ts), which slices the file
// by a {line,character} Position via getRangeInString. We inline the slice and
// drop the injectDetails / selectedCompletionInfo branches.
func extractPrefixSuffix(content string, line, col int) (prefix, suffix string) {
	lines := strings.Split(content, "\n")

	// Clamp the line so a cursor past EOF lands on the last line.
	if line < 0 {
		line = 0
	}
	if line >= len(lines) {
		line = len(lines) - 1
	}

	// Clamp the column within the cursor's line.
	cur := lines[line]
	if col < 0 {
		col = 0
	}
	if col > len(cur) {
		col = len(cur)
	}

	// Prefix: all whole lines above + the head of the cursor line.
	var pb strings.Builder
	for i := 0; i < line; i++ {
		pb.WriteString(lines[i])
		pb.WriteByte('\n')
	}
	pb.WriteString(cur[:col])
	prefix = pb.String()

	// Suffix: the tail of the cursor line + all whole lines below.
	var sb strings.Builder
	sb.WriteString(cur[col:])
	for i := line + 1; i < len(lines); i++ {
		sb.WriteByte('\n')
		sb.WriteString(lines[i])
	}
	suffix = sb.String()

	return prefix, suffix
}

// buildFimPrompt assembles the provider-specific fill-in-the-middle prompt. The
// model was trained to see prefix and suffix wrapped in sentinel tokens and to
// continue *after* the middle token — so the prompt always ends with t.Mid and
// the model's output is the infill. We use PSM order (prefix, then suffix, then
// middle), the most common form; DeepSeek-style SPM (suffix first) would just
// swap the two middle lines.
//
// Upstream this is the `template` field in AutocompleteTemplate.ts, e.g.
// stableCodeFimTemplate = "<fim_prefix>{{{prefix}}}<fim_suffix>{{{suffix}}}<fim_middle>".
// We build it with string concatenation instead of Handlebars.
func buildFimPrompt(t FimTemplate, prefix, suffix string) string {
	var b strings.Builder
	b.WriteString(t.Pre)
	b.WriteString(prefix)
	b.WriteString(t.Suf)
	b.WriteString(suffix)
	b.WriteString(t.Mid)
	return b.String()
}

// postProcess cleans the model's raw infill into the text actually inserted at
// the cursor. FIM models are noisy: they run past the edit, repeat code that
// already exists in the suffix, and sometimes echo their own stop tokens. The
// order of operations matters — we trim sentinels first, then truncate at a
// structural boundary, then de-duplicate against the suffix, then reject blanks.
//
// Upstream the counterpart is postprocessCompletion
// (core/autocomplete/postprocessing/index.ts) plus the streamTransforms line
// filters (stopAtLines / stopAtSimilarLine). We fold the essential filters into
// one synchronous pass.
func postProcess(completion, suffix string) string {
	// 1. Strip any stop/sentinel tokens the model leaked into the text, plus a
	//    trailing endoftext marker. Cut at the earliest one so nothing after a
	//    stop token survives.
	for _, stop := range fimStopTokens {
		if i := strings.Index(completion, stop); i >= 0 {
			completion = completion[:i]
		}
	}

	// 2. Stop at the closing bracket that balances the line. A FIM model asked to
	//    fill `foo(` happily writes `bar)\n}\nmore junk`; we keep up to and
	//    including the bracket that closes what the prefix opened, dropping the
	//    runaway tail. stopAtBracket implements the single-line version.
	completion = stopAtBracket(completion)

	// 3. Trim the overlap with the suffix. The model often re-types text that is
	//    already after the cursor (e.g. it completes the call AND re-writes the
	//    next existing line). Inserting that would duplicate it, so we drop the
	//    longest tail of the completion that is a prefix of the suffix.
	completion = trimSuffixOverlap(completion, suffix)

	// 4. Reject blank / whitespace-only completions — there is nothing to insert.
	//    Upstream returns `undefined` here (isBlank / isOnlyWhitespace); we return
	//    "" so the caller can treat it as "no suggestion".
	if strings.TrimSpace(completion) == "" {
		return ""
	}

	return completion
}

// fimStopTokens — the union of the sentinel tokens both supported templates use
// to mark the end of a completion. postProcess cuts the completion at the first
// one it finds. Mirrors getStopTokens (core/autocomplete/templating/getStopTokens.ts)
// folded with the per-template `completionOptions.stop` lists.
var fimStopTokens = []string{
	"<fim_prefix>", "<fim_suffix>", "<fim_middle>", "</fim_middle>",
	"<|fim_prefix|>", "<|fim_suffix|>", "<|fim_middle|>", "<|fim_pad|>",
	"<file_sep>", "<|endoftext|>",
	"<|file_separator|>",
}

// stopAtBracket truncates the completion at the first unmatched closing bracket —
// the point where the model has finished closing what the prefix opened and is
// now running into the surrounding scope. We track nesting only for brackets that
// *open* within the completion; the first ) ] or } that has no matching opener
// inside the completion is the boundary, and we keep it (it completes the call /
// literal) but drop everything after.
//
// This is the synchronous cousin of upstream's stopAtLines + the
// BracketMatchingService (core/autocomplete/filtering/BracketMatchingService.ts),
// reduced to one line of structural awareness.
func stopAtBracket(completion string) string {
	depth := map[rune]int{} // opener rune → current open count
	openerFor := map[rune]rune{')': '(', ']': '[', '}': '{'}

	for i, r := range completion {
		switch r {
		case '(', '[', '{':
			depth[r]++
		case ')', ']', '}':
			opener := openerFor[r]
			if depth[opener] > 0 {
				depth[opener]-- // closes a bracket opened inside the completion
			} else {
				// Unmatched closer → this closes something from the prefix's scope.
				// Keep it (it finishes the construct) and stop.
				return completion[:i+len(string(r))]
			}
		}
	}
	return completion
}

// trimSuffixOverlap removes the longest tail of completion that is also a leading
// run of suffix, so we never insert text that already follows the cursor. It
// works on a trimmed view of the suffix's first non-empty line: the model's
// duplication is almost always of the immediate next code, and matching on the
// raw suffix (with leading newlines/indent) is too brittle. Returns the
// completion with the duplicated tail cut.
//
// Upstream this role is split across stopAtSimilarLine and the suffix-aware
// branches of postprocessCompletion; we implement the core idea — don't repeat
// the suffix — as one longest-overlap cut.
func trimSuffixOverlap(completion, suffix string) string {
	sufHead := firstNonEmptyLine(suffix)
	if sufHead == "" {
		return completion
	}
	// Try the longest tail of completion first; the first tail that is a prefix of
	// sufHead is the overlap to remove.
	for start := 0; start < len(completion); start++ {
		tail := completion[start:]
		if tail == "" {
			break
		}
		if strings.HasPrefix(strings.TrimSpace(sufHead), strings.TrimSpace(tail)) && strings.TrimSpace(tail) != "" {
			return completion[:start]
		}
	}
	return completion
}

// firstNonEmptyLine returns the first line of s that has non-whitespace content,
// trimmed of leading whitespace. Used to find the code immediately after the
// cursor for overlap detection.
func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		if strings.TrimSpace(ln) != "" {
			return strings.TrimLeft(ln, " \t")
		}
	}
	return ""
}

// Complete is the orchestrator: it runs the full FIM pipeline for a cursor
// position against a provider and returns the text to insert. This is the
// shrunk-down provideInlineCompletionItems (core/autocomplete/CompletionProvider.ts
// L150) — minus the debouncer, cache, snippet retrieval, and logging, which are
// optimizations around this same four-step core.
func Complete(ctx context.Context, p FimProvider, content string, line, col int) (string, error) {
	prefix, suffix := extractPrefixSuffix(content, line, col)
	_ = buildFimPrompt(p.FimTemplate(), prefix, suffix) // the wire prompt a real model would receive

	res, err := p.FIM(ctx, FimRequest{Prefix: prefix, Suffix: suffix})
	if err != nil {
		return "", err
	}
	return postProcess(res.Completion, suffix), nil
}
