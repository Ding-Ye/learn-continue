// Source: core/diff/streamDiff.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/diff/streamDiff.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// streamDiff is the heart of Continue's edit-apply: given the ORIGINAL lines and
// an async stream of the model's NEW lines, it yields DiffLine{type,line} as it
// goes — without waiting for the whole rewrite. Our Go streamDiffLines is a
// direct port of this control flow (greedy lookahead, emit old-before-new in a
// hunk, two end-of-stream edge cases). The differences: upstream's matchLine
// (excerpted below) ranks by Levenshtein distance with indentation tolerance;
// ours uses trimmed equality. And upstream streams over an AsyncGenerator
// (LineStream); we use a Go <-chan string.

// =====================  core/diff/streamDiff.ts  L14-L83  ====================
// Invariants (the comment block above the function, L5-13):
//   new + same = newLines.length      ← every streamed line is placed
//   old + same = oldLinesCopy.length  ← every original line is placed
//   lines stay in order within old and within new; old before new in a hunk
export async function* streamDiff(
  oldLines: string[],
  newLines: LineStream,
): AsyncGenerator<DiffLine> {
  const oldLinesCopy = [...oldLines]; // ← our `remaining` working slice

  // If one indentation mistake is made, others are likely. So we are more
  // permissive about matching after the first one. (We drop this flag in Go and
  // keep a single fixed fuzzy rule — see reading note 3.)
  let seenIndentationMistake = false;

  let newLineResult = await newLines.next(); // pull one streamed line at a time

  while (oldLinesCopy.length > 0 && !newLineResult.done) {
    const { matchIndex, isPerfectMatch, newLine } = matchLine(
      newLineResult.value,
      oldLinesCopy,
      seenIndentationMistake,
    );

    if (!seenIndentationMistake && newLineResult.value !== newLine) {
      seenIndentationMistake = true; // matchLine rewrote indentation → loosen up
    }

    let type: DiffType;
    const isNewLine = matchIndex === -1; // -1 means "no match ahead → inserted"

    if (isNewLine) {
      type = "new";
    } else {
      // GREEDY LOOKAHEAD: a match was found `matchIndex` lines ahead, so every
      // original line before it was skipped by the model → emit as deletions
      // first. This is exactly our `for i < m.matchIndex { emit old }` loop.
      for (let i = 0; i < matchIndex; i++) {
        yield { type: "old", line: oldLinesCopy.shift()! };
      }
      type = isPerfectMatch ? "same" : "old";
    }

    switch (type) {
      case "new": // pure insertion: keep the streamed line, touch no original
        yield { type, line: newLine };
        break;
      case "same": // unchanged: consume + emit the original
        yield { type, line: oldLinesCopy.shift()! };
        break;
      case "old": // changed: original removed (old) THEN model's line (new)
        yield { type, line: oldLinesCopy.shift()! };
        yield { type: "new", line: newLine };
        break;
      default:
        console.error(`unrecognized diff type: ${type}`);
    }
    newLineResult = await newLines.next();
  }

  // EDGE 1: stream done but originals remain → they were deleted off the end.
  if (newLineResult.done && oldLinesCopy.length > 0) {
    for (const oldLine of oldLinesCopy) {
      yield { type: "old", line: oldLine };
    }
  }

  // EDGE 2: originals exhausted but stream continues → all remaining are new.
  if (!newLineResult.done && oldLinesCopy.length === 0) {
    yield { type: "new", line: newLineResult.value };
    for await (const newLine of newLines) {
      yield { type: "new", line: newLine };
    }
  }
}
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// THE MATCHER  (core/diff/util.ts L48-95) — what our matchLine mirrors
// ---------------------------------------------------------------------------
// matchLine decides WHERE a streamed line lands among the remaining originals.
// Return shape MatchLineResult = { matchIndex, isPerfectMatch, newLine } where
// matchIndex === -1 means "no match → new line". The real ranking uses
// Levenshtein `distance` from fastest-levenshtein; we use trimmed equality.
//
//   export function matchLine(newLine, oldLines, permissiveAboutIndentation = false) {
//     // Only match an empty line if it's the very next one (our same guard):
//     if (newLine.trim() === "" && oldLines[0]?.trim() === "")
//       return { matchIndex: 0, isPerfectMatch: true, newLine: newLine.trim() };
//
//     for (let i = 0; i < oldLines.length; i++) {
//       const oldLineTrimmed = oldLines[i].trimEnd();
//       const newLineTrimmed = newLine.trimEnd();
//       // perfect (byte-equal, non-empty) → `same`:
//       if (linesMatchPerfectly(newLineTrimmed, oldLineTrimmed))
//         return { matchIndex: i, isPerfectMatch: true, newLine };
//       // fuzzy (edit-distance under a decaying threshold) → maybe indent-fix:
//       if (linesMatch(newLineTrimmed, oldLineTrimmed, i)) {
//         if (newLineTrimmed.trimStart() === oldLineTrimmed.trimStart() &&
//             (permissiveAboutIndentation || newLine.trim().length > 8))
//           return { matchIndex: i, isPerfectMatch: true, newLine: oldLines[i] };
//         return { matchIndex: i, isPerfectMatch: false, newLine }; // ← our fuzzy case
//       }
//     }
//     return { matchIndex: -1, isPerfectMatch: false, newLine };
//   }

// ---------------------------------------------------------------------------
// THE WRAPPER  (core/edit/streamDiffLines.ts L77-199) — the edit pipeline
// ---------------------------------------------------------------------------
// streamDiffLines is what the IDE actually calls for an inline edit. It builds
// oldLines from the highlighted span (L96-105), constructs an edit/apply prompt
// (constructEditPrompt / constructApplyPrompt, L29-59), streams the model
// (recursiveStream, L168), turns raw chunks into lines (streamLines), strips
// English prose + code fences (filter* from autocomplete/.../lineStream), then
// finally calls streamDiff(oldLines, lines) and re-indents (L188-194). Our
// main.go collapses all of that to: feed a slice of "model" lines straight into
// streamDiffLines. We teach the diff core, not the prompt plumbing.

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/diff/streamDiff.ts → streamDiff (L14)        — this excerpt: the
//      greedy online differ and its two end-of-stream edge cases.
// 2. core/diff/util.ts → matchLine (L48), linesMatch (L24), streamLines (L100)
//      — the matcher (edit distance + indentation rule) and chunk→line splitter.
// 3. core/edit/streamDiffLines.ts → streamDiffLines (L77)
//      — the consumer: prompt build, filter pipeline, then streamDiff + reindent.
// 4. core/diff/myers.ts → myersDiff
//      — the non-streaming Myers fallback used to diff two finished texts.
//
// That trace is the real-source map for s09 (the payoff of the edit pipeline:
// model output → structured, applyable DiffLines).
