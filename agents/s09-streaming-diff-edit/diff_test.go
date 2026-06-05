package main

import (
	"reflect"
	"testing"
)

// collect drains streamDiffLines synchronously into a slice so tests can assert
// on the full diff. It feeds `newLines` through the same channel the real model
// output would use.
func collect(original, newLines []string) []DiffLine {
	var got []DiffLine
	for dl := range streamDiffLines(original, sliceToChan(newLines)) {
		got = append(got, dl)
	}
	return got
}

// Test 1: identical input yields all `same` and nothing else.
func TestAllSame(t *testing.T) {
	lines := []string{"a", "b", "c"}
	got := collect(lines, lines)
	want := []DiffLine{
		{DiffSame, "a"},
		{DiffSame, "b"},
		{DiffSame, "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("all-same diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 2: an inserted line shows up as `new`, surrounding lines stay `same`.
func TestInsertion(t *testing.T) {
	original := []string{"a", "c"}
	newLines := []string{"a", "b", "c"}
	got := collect(original, newLines)
	want := []DiffLine{
		{DiffSame, "a"},
		{DiffNew, "b"},
		{DiffSame, "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("insertion diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 3: a deleted line shows up as `old`, surrounding lines stay `same`. The
// deletion is resolved by the greedy lookahead: "c" matches ahead, so the
// skipped "b" is emitted as old first.
func TestDeletion(t *testing.T) {
	original := []string{"a", "b", "c"}
	newLines := []string{"a", "c"}
	got := collect(original, newLines)
	want := []DiffLine{
		{DiffSame, "a"},
		{DiffOld, "b"},
		{DiffSame, "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deletion diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 4: a changed line with no match anywhere becomes new; the original it
// replaces is flushed as old at the end (invariant: old+same == len(original)).
func TestReplacement(t *testing.T) {
	original := []string{"a", "b", "c"}
	newLines := []string{"a", "B-changed", "c"}
	got := collect(original, newLines)
	want := []DiffLine{
		{DiffSame, "a"},
		// "B-changed" has no match ahead → new. "b" can't match the trailing "c"
		// either, so it's flushed as old before "c" matches.
		{DiffNew, "B-changed"},
		{DiffOld, "b"},
		{DiffSame, "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replacement diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 5: apply() reconstructs the expected file — keep new+same, drop old.
func TestApplyReconstructs(t *testing.T) {
	original := []string{
		"func Hello(name string) string {",
		"\treturn \"Hi \" + name",
		"}",
	}
	newLines := []string{
		"func Hello(name string) string {",
		"\treturn \"Hello, \" + name",
		"}",
		"",
		"func Bye() {}",
	}
	diff := streamDiffLines(original, sliceToChan(newLines))
	got := apply(diff)
	want := "func Hello(name string) string {\n\treturn \"Hello, \" + name\n}\n\nfunc Bye() {}"
	if got != want {
		t.Fatalf("apply mismatch:\n got %q\nwant %q", got, want)
	}
}

// Test 6: indentation-only change is a fuzzy match → old (original indent) +
// new (model indent). The trimmed content is identical so matchLine pairs them.
func TestIndentationTolerantMatch(t *testing.T) {
	original := []string{"if x {", "  doThing()", "}"}
	newLines := []string{"if x {", "\tdoThing()", "}"}
	got := collect(original, newLines)
	want := []DiffLine{
		{DiffSame, "if x {"},
		{DiffOld, "  doThing()"},
		{DiffNew, "\tdoThing()"},
		{DiffSame, "}"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("indentation diff mismatch:\n got %v\nwant %v", got, want)
	}
	// And the matcher reports the pairing as a (fuzzy) non-perfect match.
	m := matchLine("\tdoThing()", []string{"  doThing()"})
	if m.matchIndex != 0 || m.isPerfectMatch {
		t.Fatalf("expected fuzzy match at index 0, got %+v", m)
	}
}

// Test 7: appended lines past the end of the original are all `new`.
func TestAppendOffEnd(t *testing.T) {
	original := []string{"a"}
	newLines := []string{"a", "b", "c"}
	got := collect(original, newLines)
	want := []DiffLine{
		{DiffSame, "a"},
		{DiffNew, "b"},
		{DiffNew, "c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("append diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 8: an empty new stream deletes every original line.
func TestEmptyStreamDeletesAll(t *testing.T) {
	original := []string{"a", "b"}
	got := collect(original, []string{})
	want := []DiffLine{
		{DiffOld, "a"},
		{DiffOld, "b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty-stream diff mismatch:\n got %v\nwant %v", got, want)
	}
}

// Test 9: the streaming invariants hold (new+same == newlen, old+same == oldlen).
func TestInvariants(t *testing.T) {
	original := []string{"a", "b", "c", "d"}
	newLines := []string{"a", "x", "c", "y", "z"}
	got := collect(original, newLines)
	var nNew, nOld, nSame int
	for _, dl := range got {
		switch dl.Type {
		case DiffNew:
			nNew++
		case DiffOld:
			nOld++
		case DiffSame:
			nSame++
		}
	}
	if nNew+nSame != len(newLines) {
		t.Errorf("new+same = %d, want %d", nNew+nSame, len(newLines))
	}
	if nOld+nSame != len(original) {
		t.Errorf("old+same = %d, want %d", nOld+nSame, len(original))
	}
}
