package main

// provider.go — the small slice of shared types this chapter needs, plus the
// DiffLine type at the heart of s09. Each learn-continue session is a standalone
// Go module and redeclares only the canonical types it uses (no shared import
// path), so this file is the s09 copy of the curriculum's "Shared types catalog".
//
// s09 turns model output into structured, applyable edits. When the model
// rewrites a span of code it streams the *whole* new version line by line; we do
// NOT want to throw away the old file and reload — we want a live, line-by-line
// diff the IDE can render and the user can accept or reject. The mechanism is a
// streaming line differ:
//
//	streamDiffLines(original []string, newLines <-chan string) <-chan DiffLine
//
// Given the original lines and an incoming stream of rewritten lines, it emits
// DiffLine{type: same|new|old} incrementally, using a greedy lookahead to match
// each incoming line against the remaining originals. apply() then materializes
// the final file from that diff stream by keeping every `same` and `new` line
// and dropping every `old` line.
//
// FIDELITY GAP (read before believing the toy is exactly "how Continue works"):
// upstream Continue's matcher (core/diff/util.ts matchLine) uses Levenshtein
// edit distance with an indentation-tolerance heuristic, the diff is an
// AsyncGenerator over old lines plus a *real LLM* line stream, and
// streamDiffLines (core/edit/streamDiffLines.ts) wraps it with prompt
// construction, English-prose stripping, code-fence stripping, and a Myers
// fallback (core/diff/myers.ts). We keep the *shape* — match against remaining
// originals, emit same/old/new in order, stream as we go — but the match is a
// trimmed-equality lookahead instead of edit distance, and the "model" is just a
// channel of strings so `go test` runs offline with zero network. The
// `<-chan string` is our stand-in for upstream's `LineStream` AsyncGenerator.

// DiffType — the three kinds of diff line. This is the canonical curriculum type,
// a verbatim mirror of core/index.d.ts DiffType (L756): a line is either
// unchanged (same), added by the model (new), or removed from the original (old).
type DiffType string

const (
	// DiffSame — the line is present, unchanged, in both original and new.
	DiffSame DiffType = "same"
	// DiffNew — the line was added by the model (only in the new stream).
	DiffNew DiffType = "new"
	// DiffOld — the line was removed (only in the original).
	DiffOld DiffType = "old"
)

// DiffLine — one line of a streaming diff. Canonical curriculum type, mirrors
// core/index.d.ts DiffLine (L762-764): a tagged record of a type plus the line
// text. The whole edit pipeline is a stream of these; the IDE renders each one
// (green for new, red for old, plain for same) and apply() folds them back into
// a file.
type DiffLine struct {
	Type DiffType `json:"type"`
	Line string   `json:"line"`
}

// matchResult — what the greedy matcher reports for one incoming line. Mirrors
// the shape of upstream's MatchLineResult (core/diff/util.ts L8-16): an index
// into the *remaining* original lines (-1 means "no match → this is a new line")
// and whether the match was exact (perfect) or only fuzzy (trim-tolerant).
type matchResult struct {
	matchIndex     int  // -1 if no match; else offset into remaining old lines
	isPerfectMatch bool // true only for an exact, byte-for-byte match
}
