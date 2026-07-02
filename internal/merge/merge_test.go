package merge

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// lines tokenizes s into physical lines, each retaining its trailing newline -
// the same tokenization kit diff feeds to the differ, so merged output
// concatenates back to exact bytes. Mirrors cli.splitLines.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
		if s == "" {
			return out
		}
	}
}

// text joins physical lines back into a single string.
func text(ls []string) string { return strings.Join(ls, "") }

func sameLines(a, b []string) bool { return equal(a, b) }

// --- Clean-merge cases: exactly one side changed, or both changed identically.

func TestMerge3TakeTheirs(t *testing.T) {
	base := lines("1\n2\n3\n")
	ours := lines("1\n2\n3\n") // unchanged
	theirs := lines("1\nX\n3\n")

	r := Merge3(base, ours, theirs)
	if !r.Clean() {
		t.Fatalf("expected clean merge, got %d conflict(s)", r.Conflicts())
	}
	if got := text(r.Render("ours", "theirs")); got != "1\nX\n3\n" {
		t.Fatalf("expected theirs to win, got %q", got)
	}
}

func TestMerge3TakeOurs(t *testing.T) {
	base := lines("1\n2\n3\n")
	ours := lines("1\nY\n3\n")
	theirs := lines("1\n2\n3\n") // unchanged

	r := Merge3(base, ours, theirs)
	if !r.Clean() {
		t.Fatalf("expected clean merge, got %d conflict(s)", r.Conflicts())
	}
	if got := text(r.Render("ours", "theirs")); got != "1\nY\n3\n" {
		t.Fatalf("expected ours to win, got %q", got)
	}
}

func TestMerge3BothSameChange(t *testing.T) {
	base := lines("1\n2\n3\n")
	ours := lines("1\nX\n3\n")
	theirs := lines("1\nX\n3\n") // same change

	r := Merge3(base, ours, theirs)
	if !r.Clean() {
		t.Fatalf("expected clean merge, got %d conflict(s)", r.Conflicts())
	}
	if got := text(r.Render("ours", "theirs")); got != "1\nX\n3\n" {
		t.Fatalf("expected the shared change, got %q", got)
	}
}

func TestMerge3DisjointEdits(t *testing.T) {
	base := lines("1\n2\n3\n4\n5\n")
	ours := lines("1\n2a\n3\n4\n5\n")   // changed line 2
	theirs := lines("1\n2\n3\n4a\n5\n") // changed line 4

	r := Merge3(base, ours, theirs)
	if !r.Clean() {
		t.Fatalf("expected clean merge of disjoint edits, got %d conflict(s)", r.Conflicts())
	}
	if got := text(r.Render("ours", "theirs")); got != "1\n2a\n3\n4a\n5\n" {
		t.Fatalf("expected both disjoint edits, got %q", got)
	}
}

func TestMerge3BothInsertSame(t *testing.T) {
	base := lines("1\n2\n")
	ours := lines("1\nX\n2\n")
	theirs := lines("1\nX\n2\n")

	r := Merge3(base, ours, theirs)
	if !r.Clean() {
		t.Fatalf("expected clean merge of identical insertions, got %d conflict(s)", r.Conflicts())
	}
	if got := text(r.Render("ours", "theirs")); got != "1\nX\n2\n" {
		t.Fatalf("expected the shared insertion, got %q", got)
	}
}

// --- Conflict cases.

func TestMerge3ConflictSameLine(t *testing.T) {
	base := lines("1\n2\n3\n")
	ours := lines("1\nY\n3\n")
	theirs := lines("1\nX\n3\n")

	r := Merge3(base, ours, theirs)
	if r.Conflicts() != 1 {
		t.Fatalf("expected exactly one conflict, got %d", r.Conflicts())
	}
	// The conflicting chunk must carry the three sides of the disagreement.
	var c Chunk
	for _, ch := range r.Chunks {
		if ch.Conflict {
			c = ch
		}
	}
	if !sameLines(c.Ours, lines("Y\n")) || !sameLines(c.Base, lines("2\n")) || !sameLines(c.Theirs, lines("X\n")) {
		t.Fatalf("conflict region wrong: ours=%q base=%q theirs=%q", c.Ours, c.Base, c.Theirs)
	}
	want := "1\n<<<<<<< ours\nY\n=======\nX\n>>>>>>> theirs\n3\n"
	if got := text(r.Render("ours", "theirs")); got != want {
		t.Fatalf("rendered conflict:\n got %q\nwant %q", got, want)
	}
}

func TestMerge3BothInsertDifferent(t *testing.T) {
	base := lines("1\n2\n")
	ours := lines("1\nX\n2\n")
	theirs := lines("1\nY\n2\n")

	r := Merge3(base, ours, theirs)
	if r.Conflicts() != 1 {
		t.Fatalf("expected one conflict from differing insertions, got %d", r.Conflicts())
	}
	// The base side of the conflict is empty - both sides inserted where base
	// had nothing.
	var c Chunk
	for _, ch := range r.Chunks {
		if ch.Conflict {
			c = ch
		}
	}
	if len(c.Base) != 0 {
		t.Fatalf("expected empty base region for an insertion conflict, got %q", c.Base)
	}
}

// TestMerge3AdjacentEditsConflict pins the diff3 boundary the advisor flagged:
// two edits to adjacent lines with NO surviving common line between them share a
// single unstable region and therefore conflict, even though the edits do not
// literally overlap. This is intended, conservative behavior, not a bug.
func TestMerge3AdjacentEditsConflict(t *testing.T) {
	base := lines("1\n2\n3\n4\n")
	ours := lines("1\n2a\n3\n4\n")   // changed line 2
	theirs := lines("1\n2\n3b\n4\n") // changed the adjacent line 3

	r := Merge3(base, ours, theirs)
	if r.Conflicts() != 1 {
		t.Fatalf("expected adjacent edits with no common anchor to conflict, got %d conflict(s): %+v", r.Conflicts(), r.Chunks)
	}
}

// --- Rendering edge cases.

func TestRenderInsertsNewlineBeforeMarkerWhenMissing(t *testing.T) {
	// ours' conflicting section has no trailing newline (a file with no final
	// newline). The separator marker must still land on its own line.
	base := lines("a\n")
	ours := lines("a\nb")   // added a final line lacking a newline
	theirs := lines("a\nc") // different final line lacking a newline

	r := Merge3(base, ours, theirs)
	if r.Conflicts() != 1 {
		t.Fatalf("expected one conflict, got %d", r.Conflicts())
	}
	got := text(r.Render("ours", "theirs"))
	want := "a\n<<<<<<< ours\nb\n=======\nc\n>>>>>>> theirs\n"
	if got != want {
		t.Fatalf("newline-before-marker:\n got %q\nwant %q", got, want)
	}
	// Every physical line the renderer emits must end in a newline in this
	// case, i.e. no marker was glued onto content.
	for _, ln := range r.Render("ours", "theirs") {
		if !strings.HasSuffix(ln, "\n") {
			t.Fatalf("renderer left a line without a trailing newline: %q", ln)
		}
	}
}

func TestMerge3Empty(t *testing.T) {
	r := Merge3(nil, nil, nil)
	if !r.Clean() {
		t.Fatalf("empty merge should be clean")
	}
	if len(r.Render("ours", "theirs")) != 0 {
		t.Fatalf("empty merge should render nothing")
	}
}

// --- Property tests over generated inputs (the discriminating ones).

// randLine returns a short random line carrying a trailing newline, drawn from a
// small alphabet so duplicate lines occur and stress the matching.
func randLine(rng *rand.Rand) string {
	return fmt.Sprintf("L%d\n", rng.Intn(6))
}

// randSeq builds a random base of up to n lines.
func randSeq(rng *rand.Rand, n int) []string {
	var s []string
	for i := 0; i < n; i++ {
		s = append(s, randLine(rng))
	}
	return s
}

// randEdit derives a plausible edit of base: each line is kept, modified, or
// deleted, with occasional insertions, so the result shares structure with base
// rather than being unrelated.
func randEdit(rng *rand.Rand, base []string) []string {
	var out []string
	for _, ln := range base {
		if rng.Intn(4) == 0 { // insert before
			out = append(out, randLine(rng))
		}
		switch rng.Intn(6) {
		case 0: // delete
		case 1: // modify
			out = append(out, randLine(rng))
		default: // keep
			out = append(out, ln)
		}
	}
	if rng.Intn(3) == 0 { // maybe append
		out = append(out, randLine(rng))
	}
	return out
}

// TestMerge3IdentityReconstruction is the diff3 analog of textdiff's
// reconstruction property: when only one side changed base, the merge must
// reproduce that side's content exactly, with no conflict. This is what catches
// region-slicing off-by-ones that the fixed take-ours/take-theirs cases pass
// even when subtly buggy.
func TestMerge3IdentityReconstruction(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 3000; iter++ {
		base := randSeq(rng, rng.Intn(12))
		edit := randEdit(rng, base)

		// Only theirs changed -> result must equal the edit (ours == base).
		if r := Merge3(base, base, edit); !r.Clean() || text(r.Render("o", "t")) != text(edit) {
			t.Fatalf("iter %d take-theirs: clean=%v\n base=%q\n edit=%q\n got=%q",
				iter, r.Clean(), text(base), text(edit), text(r.Render("o", "t")))
		}
		// Only ours changed -> result must equal the edit (theirs == base).
		if r := Merge3(base, edit, base); !r.Clean() || text(r.Render("o", "t")) != text(edit) {
			t.Fatalf("iter %d take-ours: clean=%v\n base=%q\n edit=%q\n got=%q",
				iter, r.Clean(), text(base), text(edit), text(r.Render("o", "t")))
		}
	}
}

// TestMerge3DisjointZonesMergeCleanly guards kit's differentiator at scale: when
// ours edits only one side of an unchanged anchor line and theirs edits only the
// other side, the merge must be clean and equal edited-A + anchor + edited-B. The
// fixed disjoint-edits case passes even an implementation that spuriously
// conflicts on some inputs; this asserts no spurious conflict over many shapes.
func TestMerge3DisjointZonesMergeCleanly(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	anchor := "===ANCHOR===\n" // a line the random alphabet never produces
	for iter := 0; iter < 3000; iter++ {
		zoneA := randSeq(rng, rng.Intn(6))
		zoneB := randSeq(rng, rng.Intn(6))
		base := append(append(append([]string{}, zoneA...), anchor), zoneB...)

		editA := randEdit(rng, zoneA)
		editB := randEdit(rng, zoneB)
		ours := append(append(append([]string{}, editA...), anchor), zoneB...)   // changed only zone A
		theirs := append(append(append([]string{}, zoneA...), anchor), editB...) // changed only zone B

		want := text(append(append(append([]string{}, editA...), anchor), editB...))
		r := Merge3(base, ours, theirs)
		if !r.Clean() {
			t.Fatalf("iter %d: disjoint zones should merge cleanly, got %d conflict(s)\n base=%q\n ours=%q\n theirs=%q",
				iter, r.Conflicts(), text(base), text(ours), text(theirs))
		}
		if got := text(r.Render("o", "t")); got != want {
			t.Fatalf("iter %d: disjoint merge wrong\n got=%q\nwant=%q", iter, got, want)
		}
	}
}

// TestMerge3Symmetry asserts merging is symmetric under swapping ours and
// theirs: the same conflicts occur (with the two sides mirrored) and clean
// regions are identical. A fixed-orientation test could not catch an asymmetry
// in the reconciliation.
func TestMerge3Symmetry(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for iter := 0; iter < 3000; iter++ {
		base := randSeq(rng, rng.Intn(12))
		a := randEdit(rng, base)
		b := randEdit(rng, base)

		fwd := Merge3(base, a, b)
		bwd := Merge3(base, b, a)

		if fwd.Conflicts() != bwd.Conflicts() {
			t.Fatalf("iter %d: conflict counts differ (%d vs %d)", iter, fwd.Conflicts(), bwd.Conflicts())
		}
		if len(fwd.Chunks) != len(bwd.Chunks) {
			t.Fatalf("iter %d: chunk counts differ (%d vs %d)", iter, len(fwd.Chunks), len(bwd.Chunks))
		}
		for i := range fwd.Chunks {
			f, g := fwd.Chunks[i], bwd.Chunks[i]
			if f.Conflict != g.Conflict {
				t.Fatalf("iter %d chunk %d: conflict flag differs", iter, i)
			}
			if !f.Conflict {
				if !sameLines(f.Lines, g.Lines) {
					t.Fatalf("iter %d chunk %d: clean lines differ", iter, i)
				}
				continue
			}
			// Sides mirror; base is shared.
			if !sameLines(f.Ours, g.Theirs) || !sameLines(f.Theirs, g.Ours) || !sameLines(f.Base, g.Base) {
				t.Fatalf("iter %d chunk %d: conflict not mirrored", iter, i)
			}
		}
	}
}
