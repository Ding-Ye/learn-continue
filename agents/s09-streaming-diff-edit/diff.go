package main

import "strings"

// diff.go — the streaming line differ, a Go port of core/diff/streamDiff.ts
// (streamDiff, L14-83) plus the matcher it leans on, core/diff/util.ts
// (matchLine, L48-95). Two functions:
//
//	streamDiffLines(original, newLines) -> <-chan DiffLine   (the differ)
//	apply(diffLines) -> string                              (the editor)
//
// The differ is greedy and online: it pulls one rewritten line at a time and
// decides, against the *remaining* original lines, whether that line is the same
// as one ahead (emitting any skipped originals as `old` first), a fuzzy variant
// (emit `old` + `new`), or brand new (emit `new`). It never looks at future
// stream lines, so it can render a live diff while the model is still typing.

// matchLine finds where an incoming rewritten line lands among the remaining
// original lines. It returns the first matching offset (or -1 for "no match →
// this is a new line") and whether that match was exact.
//
// Port note: upstream (core/diff/util.ts L48-95) ranks candidates by Levenshtein
// distance with a distance-decaying threshold and special-cases lone brackets.
// We keep the *control flow* — scan old lines in order, prefer a perfect match,
// otherwise accept a trimmed (indentation-tolerant) match — but use plain
// trimmed equality instead of edit distance. Same emitted DiffLine shape; the
// fuzzy criterion is simpler.
func matchLine(newLine string, oldLines []string) matchResult {
	// Only match an empty incoming line against the *very next* original empty
	// line, never one further down — mirrors upstream's empty-line guard so a
	// blank line can't greedily swallow a gap. (core/diff/util.ts L54-60)
	if strings.TrimSpace(newLine) == "" {
		if len(oldLines) > 0 && strings.TrimSpace(oldLines[0]) == "" {
			return matchResult{matchIndex: 0, isPerfectMatch: true}
		}
		return matchResult{matchIndex: -1, isPerfectMatch: false}
	}

	newTrimmedEnd := strings.TrimRight(newLine, " \t")
	for i, old := range oldLines {
		oldTrimmedEnd := strings.TrimRight(old, " \t")
		// Perfect match: byte-for-byte equal (ignoring trailing whitespace) and
		// non-empty. This is the `same` case. (linesMatchPerfectly, util.ts L18-20)
		if newTrimmedEnd == oldTrimmedEnd {
			return matchResult{matchIndex: i, isPerfectMatch: true}
		}
		// Fuzzy match: same content once leading/trailing whitespace is removed —
		// i.e. only the indentation differs. Upstream treats long-enough such
		// lines as a perfect (indentation-fixed) match and shorter ones as an
		// imperfect (`old` + `new`) match. We mark it imperfect so the original's
		// indentation survives as an `old` line and the model's as a `new` line.
		if strings.TrimSpace(newLine) == strings.TrimSpace(old) && strings.TrimSpace(newLine) != "" {
			return matchResult{matchIndex: i, isPerfectMatch: false}
		}
	}
	return matchResult{matchIndex: -1, isPerfectMatch: false}
}

// streamDiffLines consumes a channel of rewritten lines and emits a channel of
// DiffLine incrementally, diffing against `original`. The returned channel is
// closed when the input stream is drained and all originals are accounted for.
//
// Invariants (copied from upstream streamDiff, core/diff/streamDiff.ts L6-13):
//   - count(new) + count(same) == len(newLines consumed)
//   - count(old) + count(same) == len(original)
//   - within old and within new, lines are emitted in their original order
//   - in a hunk, the old line is emitted before its replacement new line
func streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine {
	out := make(chan DiffLine)
	go func() {
		defer close(out)

		// A working copy we shift from as lines are matched/consumed. This is the
		// `oldLinesCopy` of upstream; len(remaining)==0 means "all originals
		// placed", which flips us into pure-insertion mode for the rest.
		remaining := append([]string(nil), original...)

		for newLine := range newLines {
			if len(remaining) == 0 {
				// Past the end of the original: everything left in the stream is
				// new. (streamDiff.ts L77-82)
				out <- DiffLine{Type: DiffNew, Line: newLine}
				continue
			}

			m := matchLine(newLine, remaining)
			if m.matchIndex == -1 {
				// No match anywhere ahead → the model inserted a line here.
				out <- DiffLine{Type: DiffNew, Line: newLine}
				continue
			}

			// A match exists at remaining[matchIndex]. Every original line BEFORE
			// it was skipped by the model, so emit those as deletions first — this
			// is the greedy lookahead that lets a single match resolve a whole
			// deleted hunk. (streamDiff.ts L44-48)
			for i := 0; i < m.matchIndex; i++ {
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
			}

			if m.isPerfectMatch {
				// Unchanged line: consume the original, emit it as `same`.
				out <- DiffLine{Type: DiffSame, Line: remaining[0]}
				remaining = remaining[1:]
			} else {
				// Fuzzy match: the original line is gone (`old`) and the model's
				// version replaces it (`new`). Emit old before new. (L59-62)
				out <- DiffLine{Type: DiffOld, Line: remaining[0]}
				remaining = remaining[1:]
				out <- DiffLine{Type: DiffNew, Line: newLine}
			}
		}

		// Stream exhausted but originals remain → they were all deleted off the
		// end. (streamDiff.ts L71-75)
		for _, old := range remaining {
			out <- DiffLine{Type: DiffOld, Line: old}
		}
	}()
	return out
}

// apply folds a diff stream back into the final file content: keep every `same`
// and `new` line (those survive into the edited file), drop every `old` line
// (those were removed). This is the "accept all" path — the IDE would instead
// let the user accept/reject each hunk, but the materialization rule is the same.
// Lines are joined with "\n"; the result has no trailing newline.
func apply(diffLines <-chan DiffLine) string {
	var kept []string
	for dl := range diffLines {
		switch dl.Type {
		case DiffSame, DiffNew:
			kept = append(kept, dl.Line)
		case DiffOld:
			// removed — skip
		}
	}
	return strings.Join(kept, "\n")
}

// sliceToChan is a tiny helper that turns a slice of lines into the kind of
// channel streamDiffLines consumes — our offline stand-in for the model's
// streaming output. Closing the channel signals end-of-stream.
func sliceToChan(lines []string) <-chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		for _, l := range lines {
			ch <- l
		}
	}()
	return ch
}
