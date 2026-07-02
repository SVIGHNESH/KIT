package worktree

import (
	"reflect"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// TestWriteManifestAgreesWithSnapshot is the load-bearing invariant: building a
// tree from Scan's manifest via WriteManifest must produce byte-identical trees
// to Snapshot's own bottom-up walk - i.e. the exact same root tree id. If this
// passes, a merge commit's tree (built from a merged Manifest) is constructed
// the same way a normal commit's tree is, so the two code paths cannot drift on
// how a manifest becomes a tree. The fixture has two levels of nesting and an
// executable file so the test actually exercises subtree recursion and mode
// preservation.
func TestWriteManifestAgreesWithSnapshot(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "# hello\n", 0o644)
	write(t, root, "src/main.go", "package main\n", 0o644)
	write(t, root, "src/util/util.go", "package util\n", 0o644)
	write(t, root, "src/run.sh", "#!/bin/sh\n", 0o755)

	store := newStore(t)
	snapID, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	if snapID == "" {
		t.Fatal("fixture produced an empty tree; the invariant test needs files")
	}

	scanned, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	builtID, err := WriteManifest(store, scanned)
	if err != nil {
		t.Fatal(err)
	}
	if builtID != snapID {
		t.Errorf("WriteManifest(Scan) tree id = %s, Snapshot tree id = %s; want equal", builtID, snapID)
	}
}

// TestWriteManifestRoundTrips asserts WriteManifest is the exact inverse of
// TreeManifest over a hand-built manifest: writing it to a tree and flattening
// that tree back must reproduce the original manifest, entry for entry. The
// fixture covers a root file, a nested file, a deeply nested file, and an
// executable file so both recursion and mode preservation are exercised. It is
// hand-built rather than random because random paths would collide on file/dir
// prefixes (a D/F conflict WriteManifest cannot encode).
func TestWriteManifestRoundTrips(t *testing.T) {
	store := newStore(t)
	m := Manifest{
		"README.md":          blob(t, store, "readme\n", objects.ModeFile),
		"src/main.go":        blob(t, store, "package main\n", objects.ModeFile),
		"src/util/deep.go":   blob(t, store, "package util\n", objects.ModeFile),
		"scripts/run.sh":     blob(t, store, "#!/bin/sh\n", objects.ModeExec),
		"scripts/lib/env.sh": blob(t, store, "export X=1\n", objects.ModeFile),
	}

	treeID, err := WriteManifest(store, m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := TreeManifest(store, treeID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, m) {
		t.Errorf("round-trip mismatch\n got  = %v\n want = %v", back, m)
	}
}

// TestWriteManifestEmpty verifies an empty manifest yields the empty tree id (no
// tree object is written), matching Snapshot's "nothing to record" contract - so
// a caller can distinguish an empty result and must not hand "" to TreeManifest.
func TestWriteManifestEmpty(t *testing.T) {
	store := newStore(t)
	id, err := WriteManifest(store, Manifest{})
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		t.Errorf("WriteManifest of an empty manifest = %q, want \"\"", id)
	}
}

// TestWriteManifestDeterministic verifies the tree id is a pure function of the
// manifest content, independent of Go's random map-iteration order, since the id
// is what a merge commit content-addresses. Building the same manifest twice must
// yield the same id.
func TestWriteManifestDeterministic(t *testing.T) {
	store := newStore(t)
	m := Manifest{
		"b.txt":     blob(t, store, "b\n", objects.ModeFile),
		"a.txt":     blob(t, store, "a\n", objects.ModeFile),
		"dir/c.txt": blob(t, store, "c\n", objects.ModeFile),
		"dir/a.txt": blob(t, store, "a\n", objects.ModeFile),
	}
	first, err := WriteManifest(store, m)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, err := WriteManifest(store, m)
		if err != nil {
			t.Fatal(err)
		}
		if again != first {
			t.Fatalf("WriteManifest is not deterministic: got %s then %s", first, again)
		}
	}
}

// TestWriteManifestRejectsDFConflict pins the documented contract limitation: a
// manifest holding both a file "a" and a file under "a/" (which a directory
// cannot represent) is rejected by EncodeTree's duplicate-name check rather than
// silently corrupting the tree. This is the breadcrumb that the merge porcelain
// must detect D/F conflicts before calling WriteManifest.
func TestWriteManifestRejectsDFConflict(t *testing.T) {
	store := newStore(t)
	m := Manifest{
		"a":   blob(t, store, "file a\n", objects.ModeFile),
		"a/b": blob(t, store, "file a/b\n", objects.ModeFile),
	}
	if _, err := WriteManifest(store, m); err == nil {
		t.Fatal("WriteManifest accepted a file/directory conflict; want an error")
	}
}
