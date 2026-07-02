package textdiff

import (
	"math/rand"
	"reflect"
	"testing"
)

// applyScript replays an edit script to reconstruct both inputs: the Equal and
// Delete lines rebuild the old input, the Equal and Insert lines rebuild the new
// one. This is the independent correctness check for Lines - it does not depend
// on what diff the algorithm chose, only that whatever it chose is self-
// consistent, so it catches any Myers indexing bug regardless of the output
// shape.
func applyScript(ops []Op) (old, new []string) {
	for _, op := range ops {
		switch op.Kind {
		case Equal:
			old = append(old, op.Text)
			new = append(new, op.Text)
		case Delete:
			old = append(old, op.Text)
		case Insert:
			new = append(new, op.Text)
		}
	}
	return old, new
}

// equalLines treats nil and empty slices as equal, which is the natural identity
// for line sequences (an empty file is an empty file however it is spelled).
func equalLines(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// TestLinesReconstructs is the load-bearing property test: over many generated
// input pairs, the edit script must rebuild both inputs exactly. A pinned-output
// test for a diff algorithm is circular (it just records whatever the code
// emits); this asserts correctness independently of the chosen script.
func TestLinesReconstructs(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	// A small alphabet makes shared lines frequent, so real snakes (and thus
	// the interesting backtracking paths) are exercised rather than every line
	// being unique.
	alphabet := []string{"a", "b", "c", "d", "e"}
	randLines := func(n int) []string {
		s := make([]string, n)
		for i := range s {
			s[i] = alphabet[r.Intn(len(alphabet))]
		}
		return s
	}

	for iter := 0; iter < 2000; iter++ {
		a := randLines(r.Intn(9))
		b := randLines(r.Intn(9))
		ops := Lines(a, b)
		gotOld, gotNew := applyScript(ops)
		if !equalLines(gotOld, a) {
			t.Fatalf("iter %d: script does not reconstruct old\n a=%q\n got=%q\n ops=%+v", iter, a, gotOld, ops)
		}
		if !equalLines(gotNew, b) {
			t.Fatalf("iter %d: script does not reconstruct new\n b=%q\n got=%q\n ops=%+v", iter, b, gotNew, ops)
		}
	}
}

// TestLinesEdgeCases covers the boundary inputs the random generator hits only
// rarely, so a regression there fails loudly rather than probabilistically.
func TestLinesEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		a, b []string
	}{
		{"both empty", nil, nil},
		{"empty to one", nil, []string{"x"}},
		{"one to empty", []string{"x"}, nil},
		{"identical", []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{"disjoint", []string{"a", "b"}, []string{"c", "d"}},
		{"insert middle", []string{"a", "c"}, []string{"a", "b", "c"}},
		{"delete middle", []string{"a", "b", "c"}, []string{"a", "c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := Lines(tc.a, tc.b)
			gotOld, gotNew := applyScript(ops)
			if !equalLines(gotOld, tc.a) || !equalLines(gotNew, tc.b) {
				t.Errorf("reconstruct mismatch: old=%q (want %q), new=%q (want %q)", gotOld, tc.a, gotNew, tc.b)
			}
		})
	}
}

// TestLinesIdenticalIsAllEqual pins the intuitive property that diffing a file
// against itself yields only Equal ops (no spurious edits).
func TestLinesIdenticalIsAllEqual(t *testing.T) {
	in := []string{"one", "two", "three"}
	for _, op := range Lines(in, in) {
		if op.Kind != Equal {
			t.Fatalf("identical inputs produced a non-Equal op: %+v", op)
		}
	}
}

// TestUnifiedHunkRanges pins the unified-diff line arithmetic on a concrete edit:
// a single replaced middle line, with full context, must report the exact
// 1-based ranges a "@@" header renders.
func TestUnifiedHunkRanges(t *testing.T) {
	a := []string{"1", "2", "3", "4", "5"}
	b := []string{"1", "2", "X", "4", "5"}
	hunks := Unified(a, b, 3)
	if len(hunks) != 1 {
		t.Fatalf("got %d hunks, want 1", len(hunks))
	}
	h := hunks[0]
	if h.OldStart != 1 || h.OldCount != 5 || h.NewStart != 1 || h.NewCount != 5 {
		t.Errorf("ranges = -%d,%d +%d,%d, want -1,5 +1,5", h.OldStart, h.OldCount, h.NewStart, h.NewCount)
	}
	// The window must hold: 2 leading context, one delete, one insert, 2 trailing.
	var del, ins, eq int
	for _, op := range h.Ops {
		switch op.Kind {
		case Delete:
			del++
		case Insert:
			ins++
		case Equal:
			eq++
		}
	}
	if del != 1 || ins != 1 || eq != 4 {
		t.Errorf("op counts del=%d ins=%d eq=%d, want 1/1/4", del, ins, eq)
	}
}

// TestUnifiedSeparateHunks verifies that two changes far apart (more than
// 2*context unchanged lines between them) are reported as two hunks, while a
// clean input yields none.
func TestUnifiedSeparateHunks(t *testing.T) {
	a := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	b := []string{"A", "b", "c", "d", "e", "f", "g", "h", "i", "J"}
	if got := len(Unified(a, b, 1)); got != 2 {
		t.Errorf("far-apart changes gave %d hunks, want 2", got)
	}
	if got := len(Unified(a, a, 3)); got != 0 {
		t.Errorf("identical inputs gave %d hunks, want 0", got)
	}
}

// TestUnifiedPureInsertionRange pins the boundary convention: inserting into an
// empty input reports the old side as "-0,0".
func TestUnifiedPureInsertionRange(t *testing.T) {
	hunks := Unified(nil, []string{"x", "y"}, 3)
	if len(hunks) != 1 {
		t.Fatalf("got %d hunks, want 1", len(hunks))
	}
	h := hunks[0]
	if h.OldStart != 0 || h.OldCount != 0 || h.NewStart != 1 || h.NewCount != 2 {
		t.Errorf("ranges = -%d,%d +%d,%d, want -0,0 +1,2", h.OldStart, h.OldCount, h.NewStart, h.NewCount)
	}
}
