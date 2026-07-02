package history

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// dummyTree is a syntactically valid object id used as the tree field of test
// commits. IsAncestor only ever reads a commit's parents, so the tree need not
// point at a real tree object.
var dummyTree = strings.Repeat("a", objects.IDLen)

// mkCommit writes a commit with the given parents and a distinct message (so
// two commits sharing a tree and parents still get distinct ids) and returns its
// id. The message is what keeps sibling commits - B and C below, both children
// of A - from colliding into one object.
func mkCommit(t *testing.T, store *objects.Store, message string, parents ...string) string {
	t.Helper()
	encoded, err := objects.EncodeCommit(objects.Commit{
		Tree:      dummyTree,
		Parents:   parents,
		Author:    "Test User <test@kit.example> 1700000000 +0000",
		Committer: "Test User <test@kit.example> 1700000000 +0000",
		Message:   message,
	})
	if err != nil {
		t.Fatalf("encode commit %q: %v", message, err)
	}
	id, err := store.Write(objects.KindCommit, encoded)
	if err != nil {
		t.Fatalf("write commit %q: %v", message, err)
	}
	return id
}

// buildGraph constructs this commit DAG in a fresh store and returns the ids:
//
//	A ── B ── D ── M
//	 \            /
//	  ─────── C ─┘
//
// A is the root; B and C diverge from it; D follows B; and M is a merge commit
// with parents D (first) and C (second). It exercises a linear chain, a fork,
// and a diamond (M reaches A by two distinct paths).
func buildGraph(t *testing.T) (store *objects.Store, a, b, c, d, m string) {
	t.Helper()
	store = objects.NewStore(t.TempDir())
	a = mkCommit(t, store, "A")
	b = mkCommit(t, store, "B", a)
	c = mkCommit(t, store, "C", a)
	d = mkCommit(t, store, "D", b)
	m = mkCommit(t, store, "M", d, c)
	return store, a, b, c, d, m
}

func TestIsAncestor(t *testing.T) {
	store, a, b, c, d, m := buildGraph(t)

	cases := []struct {
		name              string
		ancestor, descend string
		want              bool
	}{
		{"self is its own ancestor", a, a, true},
		{"root ancestor of child", a, b, true},
		{"root ancestor of grandchild", a, d, true},
		{"parent ancestor of child", b, d, true},
		{"child is not ancestor of parent", d, b, false},
		{"diverged siblings are unrelated (b,c)", b, c, false},
		{"diverged siblings are unrelated (c,b)", c, b, false},
		{"root reaches merge through both sides", a, m, true},
		{"merge's first parent is an ancestor", d, m, true},
		{"merge's second parent is an ancestor", c, m, true},
		{"deep ancestor of merge via first parent", b, m, true},
		{"merge is not an ancestor of its parent", m, d, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IsAncestor(store, tc.ancestor, tc.descend)
			if err != nil {
				t.Fatalf("IsAncestor: %v", err)
			}
			if got != tc.want {
				t.Errorf("IsAncestor = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestIsAncestorRejectsBadAncestorID verifies a malformed ancestor id is a loud
// error, not a silent false that would let a caller draw a wrong conclusion.
func TestIsAncestorRejectsBadAncestorID(t *testing.T) {
	store, _, _, _, _, m := buildGraph(t)
	if _, err := IsAncestor(store, "not-a-valid-id", m); err == nil {
		t.Fatal("IsAncestor with a malformed ancestor id should error")
	}
}

// TestIsAncestorMissingCommit verifies a descendant that is not in the store
// surfaces the read error rather than reporting a bogus false.
func TestIsAncestorMissingCommit(t *testing.T) {
	store, a, _, _, _, _ := buildGraph(t)
	missing := strings.Repeat("b", objects.IDLen)
	if _, err := IsAncestor(store, a, missing); err == nil {
		t.Fatal("IsAncestor over a missing descendant commit should error")
	}
}

// mergeBase is a test helper that calls MergeBase and asserts it is symmetric -
// MergeBase(a,b) must equal MergeBase(b,a) for every input, since the base set
// does not depend on argument order even though the reduction loop iterates in
// one direction. Both orientations are returned sorted, so a plain compare is
// enough; the helper fatals if they disagree and otherwise returns the set.
func mergeBase(t *testing.T, store *objects.Store, a, b string) []string {
	t.Helper()
	ab, err := MergeBase(store, a, b)
	if err != nil {
		t.Fatalf("MergeBase(a, b): %v", err)
	}
	ba, err := MergeBase(store, b, a)
	if err != nil {
		t.Fatalf("MergeBase(b, a): %v", err)
	}
	if !reflect.DeepEqual(ab, ba) {
		t.Fatalf("MergeBase not symmetric: (a,b)=%v (b,a)=%v", ab, ba)
	}
	return ab
}

// TestMergeBaseSingle covers every case that has exactly one best common
// ancestor: a diamond, a fast-forward relationship, and a commit against
// itself. A single base is where the maximal-element reduction has to correctly
// discard the deeper shared ancestors (A below is reachable from every commit
// but is never the answer once a lower common ancestor exists).
func TestMergeBaseSingle(t *testing.T) {
	store, a, b, c, d, m := buildGraph(t)

	cases := []struct {
		name string
		x, y string
		want string
	}{
		{"diamond bases at the fork", d, c, a},
		{"sibling bases at the fork", b, c, a},
		{"one side already on the other's history", d, m, d},
		{"fast-forward base is the older commit", a, d, a},
		{"self base is itself", b, b, b},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mergeBase(t, store, tc.x, tc.y)
			if !reflect.DeepEqual(got, []string{tc.want}) {
				t.Errorf("MergeBase = %v, want [%s]", got, tc.want)
			}
		})
	}
}

// TestMergeBaseCrissCross is the load-bearing test: a criss-cross history has
// two equally-good merge bases, and asserting the exact set {B, C} (not just a
// length or membership) is what proves MergeBase returns every maximal base
// rather than collapsing to the first one it finds. This is the whole reason
// MergeBase returns a slice.
//
//	  A
//	 / \
//	B   C
//	|\ /|
//	| X |
//	|/ \|
//	D   E     D = merge(B, C), E = merge(C, B)
func TestMergeBaseCrissCross(t *testing.T) {
	store := objects.NewStore(t.TempDir())
	a := mkCommit(t, store, "A")
	b := mkCommit(t, store, "B", a)
	c := mkCommit(t, store, "C", a)
	d := mkCommit(t, store, "D", b, c)
	e := mkCommit(t, store, "E", c, b)

	got := mergeBase(t, store, d, e)

	want := []string{b, c}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MergeBase(D, E) = %v, want %v (the two criss-cross bases)", got, want)
	}
}

// TestMergeBaseUnrelated verifies two independent root commits (no shared
// history) yield an empty result - proving MergeBase distinguishes "no common
// ancestor" from any real base rather than crashing or inventing one. The merge
// porcelain relies on this being empty, not up-to-date.
func TestMergeBaseUnrelated(t *testing.T) {
	store := objects.NewStore(t.TempDir())
	root1 := mkCommit(t, store, "root one")
	root2 := mkCommit(t, store, "root two")

	got := mergeBase(t, store, root1, root2)
	if len(got) != 0 {
		t.Errorf("MergeBase of unrelated roots = %v, want empty", got)
	}
}

// TestMergeBaseRejectsBadID verifies a malformed id on either side is a loud
// error, mirroring IsAncestor's contract.
func TestMergeBaseRejectsBadID(t *testing.T) {
	store, a, _, _, _, _ := buildGraph(t)
	if _, err := MergeBase(store, "not-a-valid-id", a); err == nil {
		t.Fatal("MergeBase with a malformed first id should error")
	}
	if _, err := MergeBase(store, a, "not-a-valid-id"); err == nil {
		t.Fatal("MergeBase with a malformed second id should error")
	}
}

// TestMergeBaseMissingCommit verifies a commit that is not in the store surfaces
// the read error rather than a silently short ancestor set.
func TestMergeBaseMissingCommit(t *testing.T) {
	store, a, _, _, _, _ := buildGraph(t)
	missing := strings.Repeat("b", objects.IDLen)
	if _, err := MergeBase(store, a, missing); err == nil {
		t.Fatal("MergeBase over a missing commit should error")
	}
}
