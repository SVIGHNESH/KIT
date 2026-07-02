// Package merge performs a line-level three-way merge of a single file - the
// classic diff3 reconciliation two diverged branches need once kit knows their
// merge base.
//
// Given three versions of a file - base (the common ancestor), ours (the
// current branch) and theirs (the branch being merged) - Merge3 decides, region
// by region, whose change to keep: if only one side changed a region, that
// side's version wins silently; if both sides made the same change, that shared
// change wins; only when the two sides changed the same region differently is
// the region a conflict. This is the merge every developer expects, and it is
// what lets two people edit different parts of the same file and merge cleanly.
//
// The package is deliberately agnostic about what a "line" is, exactly like
// internal/textdiff (which it builds on for the underlying matching): it
// compares opaque strings and never inspects their bytes. Callers feed it
// physical lines that carry their own trailing newline - the same tokenization
// kit diff uses - so the merged output concatenates back to exact file bytes and
// stays consistent with blob ids. Rendering the git-style conflict markers is a
// separate concern (Result.Render), because the branch-name labels on those
// markers belong to the porcelain, not to the merge logic.
//
// Content is all this package reconciles. Binary files (which must never be fed
// to a line merge), file modes, and additions/deletions of whole paths are the
// tree-level merge's concern, layered on top of this.
package merge

import "github.com/openencrypt/kit/internal/textdiff"

// Chunk is one contiguous region of a merged file. A clean chunk carries the
// agreed merged Lines and no conflict. A conflicting chunk carries the three
// sides of the disagreement (Ours, Base, Theirs) and empty Lines, leaving the
// resolution to a human via the rendered markers.
type Chunk struct {
	Conflict bool

	// Lines holds the merged content when Conflict is false.
	Lines []string

	// Ours, Base and Theirs hold the three versions of the region when
	// Conflict is true (any of them may be empty, e.g. a region one side added
	// and the other left absent).
	Ours   []string
	Base   []string
	Theirs []string
}

// Result is the outcome of a three-way merge: an ordered list of chunks that,
// concatenated, cover the whole file.
type Result struct {
	Chunks []Chunk
}

// Clean reports whether the merge produced no conflicts.
func (r Result) Clean() bool { return r.Conflicts() == 0 }

// Conflicts counts the conflicting chunks.
func (r Result) Conflicts() int {
	n := 0
	for _, c := range r.Chunks {
		if c.Conflict {
			n++
		}
	}
	return n
}

// Merge3 reconciles ours and theirs against their common ancestor base and
// returns the merged result as a sequence of chunks.
//
// The algorithm is diff3. It first finds, via the same Myers matching kit diff
// uses, which base lines survive unchanged in ours and which survive unchanged
// in theirs. A base line that survives in both is a synchronization point - a
// stable anchor shared by all three versions. Between two consecutive anchors
// lies one region per version; that triple of regions is reconciled:
//
//   - if ours equals base there, only theirs changed it -> keep theirs;
//   - if theirs equals base there, only ours changed it -> keep ours;
//   - if ours equals theirs there, both made the same change -> keep it;
//   - otherwise the two sides disagree -> a conflict.
//
// Because an anchor must be unchanged in both sides, two edits with no surviving
// common line between them fall into a single region and conflict together, even
// if they are to adjacent lines - the conservative, correct diff3 behavior.
func Merge3(base, ours, theirs []string) Result {
	oursOf := matchMap(commonPairs(base, ours))
	theirsOf := matchMap(commonPairs(base, theirs))

	// Synchronization points: base indices unchanged in both ours and theirs.
	// Walking base in order yields ours/theirs indices in order too, since each
	// match list is monotone. Sentinels at the start (-1,-1,-1) and end (the
	// lengths) let the loop treat the head and tail regions uniformly.
	type sync struct{ o, a, b int }
	syncs := []sync{{-1, -1, -1}}
	for o := 0; o < len(base); o++ {
		a, okA := oursOf[o]
		b, okB := theirsOf[o]
		if okA && okB {
			syncs = append(syncs, sync{o, a, b})
		}
	}
	syncs = append(syncs, sync{len(base), len(ours), len(theirs)})

	var chunks []Chunk
	var clean []string // accumulates clean lines so adjacent clean regions coalesce
	flush := func() {
		if len(clean) > 0 {
			chunks = append(chunks, Chunk{Lines: clean})
			clean = nil
		}
	}

	for i := 1; i < len(syncs); i++ {
		prev, cur := syncs[i-1], syncs[i]

		// The region strictly between the two anchors, in each version.
		oReg := base[prev.o+1 : cur.o]
		aReg := ours[prev.a+1 : cur.a]
		bReg := theirs[prev.b+1 : cur.b]

		switch {
		case equal(aReg, oReg):
			clean = append(clean, bReg...) // only theirs changed
		case equal(bReg, oReg):
			clean = append(clean, aReg...) // only ours changed
		case equal(aReg, bReg):
			clean = append(clean, aReg...) // both changed the same way
		default:
			flush()
			chunks = append(chunks, Chunk{
				Conflict: true,
				Ours:     append([]string(nil), aReg...),
				Base:     append([]string(nil), oReg...),
				Theirs:   append([]string(nil), bReg...),
			})
		}

		// Emit the anchor line itself (identical in all three versions). The end
		// sentinel is not a real line.
		if cur.o < len(base) {
			clean = append(clean, base[cur.o])
		}
	}
	flush()

	return Result{Chunks: chunks}
}

// commonPairs returns the matched (aIndex, bIndex) pairs of a and b - the lines
// they share, in order - derived from the Myers edit script. An Equal op is a
// shared line advancing both cursors; a Delete advances only a; an Insert only
// b.
func commonPairs(a, b []string) [][2]int {
	var pairs [][2]int
	ai, bi := 0, 0
	for _, op := range textdiff.Lines(a, b) {
		switch op.Kind {
		case textdiff.Equal:
			pairs = append(pairs, [2]int{ai, bi})
			ai++
			bi++
		case textdiff.Delete:
			ai++
		case textdiff.Insert:
			bi++
		}
	}
	return pairs
}

// matchMap turns a list of (from, to) index pairs into a lookup from the first
// index to the second.
func matchMap(pairs [][2]int) map[int]int {
	m := make(map[int]int, len(pairs))
	for _, p := range pairs {
		m[p[0]] = p[1]
	}
	return m
}

// equal reports whether two line slices are element-wise identical. Two empty
// slices are equal, so an untouched (empty) region matches base.
func equal(x, y []string) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
