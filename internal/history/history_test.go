package history

import (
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
