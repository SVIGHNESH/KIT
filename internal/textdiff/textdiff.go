// Package textdiff computes a line-oriented diff between two sequences of
// strings and groups the result into unified-diff hunks.
//
// The core is Myers' O(ND) shortest-edit-script algorithm ("An O(ND)
// Difference Algorithm and Its Variations", Eugene W. Myers, 1986): for inputs
// that share most of their lines - the common case for source files - the work
// is proportional to the size of the edit, not the size of the files.
//
// The package is deliberately agnostic about what a "line" is: it compares
// opaque strings and never inspects their bytes. kit's diff porcelain feeds it
// physical lines that carry their own trailing newline, so a change that only
// adds or removes a final newline is a real difference here - which is what
// keeps kit diff consistent with kit status (two files differ as strings
// exactly when their bytes, and therefore their blob ids, differ).
package textdiff

// OpKind classifies one line in an edit script.
type OpKind int

const (
	// Equal marks a line present unchanged in both inputs.
	Equal OpKind = iota
	// Delete marks a line present in the old input but not the new.
	Delete
	// Insert marks a line present in the new input but not the old.
	Insert
)

// Op is one line of an edit script: a kind and the line's text.
type Op struct {
	Kind OpKind
	Text string
}

// Hunk is a contiguous run of an edit script with a little surrounding context,
// carrying the 1-based line ranges it covers in each input so it can be rendered
// as a unified-diff "@@ -OldStart,OldCount +NewStart,NewCount @@" header.
//
// When a side contributes no lines (a pure insertion or deletion), its Count is
// 0 and its Start is the line number it follows in that input (0 at the top of
// the file), matching the unified-diff convention.
type Hunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
	Ops                []Op
}

// Lines computes a shortest edit script transforming a into b. Concatenating the
// Equal and Delete texts (in order) reproduces a; concatenating the Equal and
// Insert texts reproduces b. When both inputs are empty the script is empty.
func Lines(a, b []string) []Op {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	return backtrack(a, b, shortestEditTrace(a, b))
}

// shortestEditTrace runs the forward pass of Myers' algorithm, returning the
// sequence of frontier arrays (one per edit-distance d) that backtrack replays
// to recover the actual script. Each frontier V is indexed by diagonal k, offset
// by max so negative diagonals land in range.
func shortestEditTrace(a, b []string) [][]int {
	n, m := len(a), len(b)
	max := n + m
	offset := max

	v := make([]int, 2*max+1)
	var trace [][]int
	for d := 0; d <= max; d++ {
		trace = append(trace, append([]int(nil), v...))
		for k := -d; k <= d; k += 2 {
			// Choose whether to arrive on diagonal k by moving down from
			// k+1 (an insertion) or right from k-1 (a deletion), preferring
			// whichever reaches further.
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			// Extend along the diagonal through all equal lines (a snake).
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				return trace
			}
		}
	}
	return trace // unreachable: the loop always reaches (n, m) within max steps
}

// backtrack walks the frontier snapshots from the end back to the origin,
// turning each recorded move into an Op. It builds the script in reverse and
// flips it, so the returned slice reads front to back.
func backtrack(a, b []string, trace [][]int) []Op {
	offset := len(a) + len(b)
	x, y := len(a), len(b)

	var rev []Op
	for d := len(trace) - 1; d >= 0; d-- {
		v := trace[d]
		k := x - y

		var prevK int
		if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[offset+prevK]
		prevY := prevX - prevK

		// Diagonal (snake) moves are Equal lines shared by both inputs.
		for x > prevX && y > prevY {
			rev = append(rev, Op{Kind: Equal, Text: a[x-1]})
			x--
			y--
		}
		if d > 0 {
			if x == prevX {
				rev = append(rev, Op{Kind: Insert, Text: b[y-1]})
			} else {
				rev = append(rev, Op{Kind: Delete, Text: a[x-1]})
			}
		}
		x, y = prevX, prevY
	}

	ops := make([]Op, len(rev))
	for i := range rev {
		ops[i] = rev[len(rev)-1-i]
	}
	return ops
}

// Unified groups the edit script for a and b into hunks, each padded with up to
// context unchanged lines on either side. Change runs separated by 2*context or
// fewer unchanged lines are merged into a single hunk so their context does not
// overlap. An input pair with no differences produces no hunks.
func Unified(a, b []string, context int) []Hunk {
	ops := Lines(a, b)

	var changed []int
	for i, op := range ops {
		if op.Kind != Equal {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return nil
	}

	var hunks []Hunk
	first, last := changed[0], changed[0]
	flush := func() {
		lo := first - context
		if lo < 0 {
			lo = 0
		}
		hi := last + context + 1
		if hi > len(ops) {
			hi = len(ops)
		}
		hunks = append(hunks, makeHunk(ops, lo, hi))
	}
	for _, c := range changed[1:] {
		if c-last-1 <= 2*context {
			last = c
		} else {
			flush()
			first, last = c, c
		}
	}
	flush()
	return hunks
}

// makeHunk builds the Hunk covering ops[lo:hi], computing the 1-based line ranges
// from how many lines precede the window in each input.
func makeHunk(ops []Op, lo, hi int) Hunk {
	oldBefore, newBefore := 0, 0
	for k := 0; k < lo; k++ {
		if ops[k].Kind != Insert {
			oldBefore++
		}
		if ops[k].Kind != Delete {
			newBefore++
		}
	}

	oldCount, newCount := 0, 0
	for k := lo; k < hi; k++ {
		if ops[k].Kind != Insert {
			oldCount++
		}
		if ops[k].Kind != Delete {
			newCount++
		}
	}

	oldStart, newStart := oldBefore, newBefore
	if oldCount > 0 {
		oldStart++
	}
	if newCount > 0 {
		newStart++
	}
	return Hunk{
		OldStart: oldStart, OldCount: oldCount,
		NewStart: newStart, NewCount: newCount,
		Ops: append([]Op(nil), ops[lo:hi]...),
	}
}
