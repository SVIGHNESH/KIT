package worktree

import (
	"sort"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// mergedContent reads back the content of the blob a merged manifest entry
// references, so a test can assert what MergeManifests actually wrote.
func mergedContent(t *testing.T, store *objects.Store, m Manifest, path string) string {
	t.Helper()
	e, ok := m[path]
	if !ok {
		t.Fatalf("merged manifest has no entry for %q", path)
	}
	b, err := readBlobContent(store, e.ID)
	if err != nil {
		t.Fatalf("read merged blob for %q: %v", path, err)
	}
	return string(b)
}

func mustMerge(t *testing.T, store *objects.Store, base, ours, theirs Manifest) MergeResult {
	t.Helper()
	r, err := MergeManifests(store, base, ours, theirs, "ours", "theirs")
	if err != nil {
		t.Fatalf("MergeManifests: %v", err)
	}
	return r
}

// TestMergeManifestsTakesEachSidesSoleChange covers the clean baseline: a file
// only ours changed is taken from ours, a file only theirs changed is taken from
// theirs, and an untouched file is kept - all without conflict.
func TestMergeManifestsTakesEachSidesSoleChange(t *testing.T) {
	store := newStore(t)
	base := Manifest{
		"ours.txt":   blob(t, store, "v1\n", objects.ModeFile),
		"theirs.txt": blob(t, store, "v1\n", objects.ModeFile),
		"stable.txt": blob(t, store, "same\n", objects.ModeFile),
	}
	ours := Manifest{
		"ours.txt":   blob(t, store, "v2\n", objects.ModeFile), // ours edited
		"theirs.txt": blob(t, store, "v1\n", objects.ModeFile), // unchanged
		"stable.txt": blob(t, store, "same\n", objects.ModeFile),
	}
	theirs := Manifest{
		"ours.txt":   blob(t, store, "v1\n", objects.ModeFile), // unchanged
		"theirs.txt": blob(t, store, "v3\n", objects.ModeFile), // theirs edited
		"stable.txt": blob(t, store, "same\n", objects.ModeFile),
	}

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %v", r.Conflicts)
	}
	if got := mergedContent(t, store, r.Manifest, "ours.txt"); got != "v2\n" {
		t.Errorf("ours.txt = %q, want ours' edit v2", got)
	}
	if got := mergedContent(t, store, r.Manifest, "theirs.txt"); got != "v3\n" {
		t.Errorf("theirs.txt = %q, want theirs' edit v3", got)
	}
	if got := mergedContent(t, store, r.Manifest, "stable.txt"); got != "same\n" {
		t.Errorf("stable.txt = %q, want unchanged", got)
	}
}

// TestMergeManifestsDisjointCleanMerge is the differentiator: both branches
// edited the same file in non-overlapping regions. The engine must route it
// through the line merge and produce a clean combined file, no conflict.
func TestMergeManifestsDisjointCleanMerge(t *testing.T) {
	store := newStore(t)
	base := Manifest{"f": blob(t, store, "1\n2\n3\n4\n5\n", objects.ModeFile)}
	ours := Manifest{"f": blob(t, store, "1\n2a\n3\n4\n5\n", objects.ModeFile)}   // changed line 2
	theirs := Manifest{"f": blob(t, store, "1\n2\n3\n4a\n5\n", objects.ModeFile)} // changed line 4

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 0 {
		t.Fatalf("disjoint edits should merge cleanly, got conflicts %v", r.Conflicts)
	}
	if got := mergedContent(t, store, r.Manifest, "f"); got != "1\n2a\n3\n4a\n5\n" {
		t.Errorf("merged f = %q, want both disjoint edits", got)
	}
}

// TestMergeManifestsOverlapConflict pins the both-modified overlap: both sides
// changed the same line differently, so the file conflicts and the working-tree
// content carries git-style markers labelled with the branch names.
func TestMergeManifestsOverlapConflict(t *testing.T) {
	store := newStore(t)
	base := Manifest{"f": blob(t, store, "1\n2\n3\n", objects.ModeFile)}
	ours := Manifest{"f": blob(t, store, "1\nOURS\n3\n", objects.ModeFile)}
	theirs := Manifest{"f": blob(t, store, "1\nTHEIRS\n3\n", objects.ModeFile)}

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 1 || r.Conflicts[0] != "f" {
		t.Fatalf("expected f to conflict, got %v", r.Conflicts)
	}
	want := "1\n<<<<<<< ours\nOURS\n=======\nTHEIRS\n>>>>>>> theirs\n3\n"
	if got := mergedContent(t, store, r.Manifest, "f"); got != want {
		t.Errorf("conflict content:\n got %q\nwant %q", got, want)
	}
}

// TestMergeManifestsModifyDeleteConflict covers a path one side modified and the
// other deleted: an irreconcilable disagreement that must conflict, keeping the
// modified content so the user sees what deletion would discard. The mirror
// (ours deletes, theirs modifies) must behave symmetrically.
func TestMergeManifestsModifyDeleteConflict(t *testing.T) {
	store := newStore(t)
	baseEntry := blob(t, store, "keep me\n", objects.ModeFile)
	oursEdit := blob(t, store, "keep me, edited\n", objects.ModeFile)

	// ours modifies, theirs deletes.
	base := Manifest{"f": baseEntry}
	ours := Manifest{"f": oursEdit}
	theirs := Manifest{} // deleted

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 1 || r.Conflicts[0] != "f" {
		t.Fatalf("modify/delete should conflict, got %v", r.Conflicts)
	}
	if r.Manifest["f"] != oursEdit {
		t.Errorf("modify/delete kept %v, want ours' modified entry %v", r.Manifest["f"], oursEdit)
	}

	// Mirror: ours deletes, theirs modifies.
	rm := mustMerge(t, store, Manifest{"f": baseEntry}, Manifest{}, Manifest{"f": oursEdit})
	if len(rm.Conflicts) != 1 || rm.Conflicts[0] != "f" {
		t.Fatalf("delete/modify should conflict, got %v", rm.Conflicts)
	}
	if rm.Manifest["f"] != oursEdit {
		t.Errorf("delete/modify kept %v, want theirs' modified entry %v", rm.Manifest["f"], oursEdit)
	}
}

// TestMergeManifestsAddAddConflict covers both branches adding the same new path
// with different content (no base version): a conflict with an empty base side,
// rendered with markers.
func TestMergeManifestsAddAddConflict(t *testing.T) {
	store := newStore(t)
	base := Manifest{}
	ours := Manifest{"new.txt": blob(t, store, "ours line\n", objects.ModeFile)}
	theirs := Manifest{"new.txt": blob(t, store, "theirs line\n", objects.ModeFile)}

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 1 || r.Conflicts[0] != "new.txt" {
		t.Fatalf("add/add of differing content should conflict, got %v", r.Conflicts)
	}
	want := "<<<<<<< ours\nours line\n=======\ntheirs line\n>>>>>>> theirs\n"
	if got := mergedContent(t, store, r.Manifest, "new.txt"); got != want {
		t.Errorf("add/add conflict content:\n got %q\nwant %q", got, want)
	}
}

// TestMergeManifestsBothAddedSame covers both branches adding a new path with
// identical content: no base, but the two sides agree, so it is a clean add.
func TestMergeManifestsBothAddedSame(t *testing.T) {
	store := newStore(t)
	same := blob(t, store, "shared\n", objects.ModeFile)
	r := mustMerge(t, store, Manifest{}, Manifest{"n": same}, Manifest{"n": same})
	if len(r.Conflicts) != 0 {
		t.Fatalf("identical add/add should be clean, got %v", r.Conflicts)
	}
	if r.Manifest["n"] != same {
		t.Errorf("both-added-same = %v, want the shared entry %v", r.Manifest["n"], same)
	}
}

// TestMergeManifestsBinaryConflict verifies that a file both sides changed is
// NOT line-merged when a version is binary: it is reported as a whole-file
// conflict and ours' content is kept verbatim (no markers spliced into binary
// bytes).
func TestMergeManifestsBinaryConflict(t *testing.T) {
	store := newStore(t)
	base := Manifest{"img": blob(t, store, "a\x00base\n", objects.ModeFile)}
	oursEntry := blob(t, store, "a\x00ours\n", objects.ModeFile)
	theirsEntry := blob(t, store, "a\x00theirs\n", objects.ModeFile)

	r := mustMerge(t, store, base, Manifest{"img": oursEntry}, Manifest{"img": theirsEntry})
	if len(r.Conflicts) != 1 || r.Conflicts[0] != "img" {
		t.Fatalf("binary both-modified should conflict, got %v", r.Conflicts)
	}
	// Ours' content is kept verbatim - no line merge, no markers.
	if r.Manifest["img"] != oursEntry {
		t.Errorf("binary conflict kept %v, want ours' entry verbatim %v", r.Manifest["img"], oursEntry)
	}
}

// TestMergeManifestsCleanDeletes covers the delete decisions that must NOT
// conflict: a file one side deleted and the other left untouched is deleted, a
// file added by only one side is kept, and a file both sides deleted is gone.
func TestMergeManifestsCleanDeletes(t *testing.T) {
	store := newStore(t)
	v1 := blob(t, store, "v1\n", objects.ModeFile)
	added := blob(t, store, "new\n", objects.ModeFile)

	base := Manifest{
		"gone-theirs.txt": v1, // theirs deletes, ours untouched
		"gone-both.txt":   v1, // both delete
	}
	ours := Manifest{
		"gone-theirs.txt": v1,    // untouched
		"added-ours.txt":  added, // ours adds
	}
	theirs := Manifest{
		// gone-theirs.txt deleted, gone-both.txt deleted
	}

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 0 {
		t.Fatalf("clean deletes should not conflict, got %v", r.Conflicts)
	}
	if _, ok := r.Manifest["gone-theirs.txt"]; ok {
		t.Error("gone-theirs.txt should be deleted (theirs removed an unchanged file)")
	}
	if _, ok := r.Manifest["gone-both.txt"]; ok {
		t.Error("gone-both.txt should be gone (both deleted)")
	}
	if r.Manifest["added-ours.txt"] != added {
		t.Error("added-ours.txt should be kept (added only by ours)")
	}
}

// TestMergeManifestsModeChangeClean covers a one-sided mode change: theirs makes
// an otherwise-unchanged file executable while ours leaves it alone. That is a
// clean take-theirs at the manifest level, not a conflict.
func TestMergeManifestsModeChangeClean(t *testing.T) {
	store := newStore(t)
	base := Manifest{"run": blob(t, store, "echo\n", objects.ModeFile)}
	ours := Manifest{"run": blob(t, store, "echo\n", objects.ModeFile)}   // unchanged
	theirs := Manifest{"run": blob(t, store, "echo\n", objects.ModeExec)} // only mode changed

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 0 {
		t.Fatalf("one-sided mode change should be clean, got %v", r.Conflicts)
	}
	if r.Manifest["run"].Mode != objects.ModeExec {
		t.Errorf("run mode = %q, want theirs' exec mode", r.Manifest["run"].Mode)
	}
}

// TestMergeManifestsModeConflict covers the only way two modes can genuinely
// disagree with just {file, exec}: both branches add the same new content but
// with different modes. The content is clean (identical) but the mode conflicts,
// so the path is reported as a conflict.
func TestMergeManifestsModeConflict(t *testing.T) {
	store := newStore(t)
	base := Manifest{}
	ours := Manifest{"s": blob(t, store, "code\n", objects.ModeExec)}
	theirs := Manifest{"s": blob(t, store, "code\n", objects.ModeFile)}

	r := mustMerge(t, store, base, ours, theirs)
	if len(r.Conflicts) != 1 || r.Conflicts[0] != "s" {
		t.Fatalf("differing modes on an add/add should conflict, got %v", r.Conflicts)
	}
	// Content is still intact (identical on both sides), only the mode conflicts.
	if got := mergedContent(t, store, r.Manifest, "s"); got != "code\n" {
		t.Errorf("mode-conflict content = %q, want the shared content", got)
	}
	if r.Manifest["s"].Mode != objects.ModeExec {
		t.Errorf("mode-conflict kept mode %q, want ours' mode", r.Manifest["s"].Mode)
	}
}

// TestMergeManifestsConflictsSorted asserts the reported conflicts come back in
// sorted path order (the porcelain relies on deterministic output).
func TestMergeManifestsConflictsSorted(t *testing.T) {
	store := newStore(t)
	base := Manifest{
		"b": blob(t, store, "1\n", objects.ModeFile),
		"a": blob(t, store, "1\n", objects.ModeFile),
		"c": blob(t, store, "1\n", objects.ModeFile),
	}
	ours := Manifest{
		"b": blob(t, store, "ours\n", objects.ModeFile),
		"a": blob(t, store, "ours\n", objects.ModeFile),
		"c": blob(t, store, "ours\n", objects.ModeFile),
	}
	theirs := Manifest{
		"b": blob(t, store, "theirs\n", objects.ModeFile),
		"a": blob(t, store, "theirs\n", objects.ModeFile),
		"c": blob(t, store, "theirs\n", objects.ModeFile),
	}

	r := mustMerge(t, store, base, ours, theirs)
	if !sort.StringsAreSorted(r.Conflicts) {
		t.Fatalf("conflicts not sorted: %v", r.Conflicts)
	}
	if len(r.Conflicts) != 3 {
		t.Fatalf("expected all three files to conflict, got %v", r.Conflicts)
	}
}
