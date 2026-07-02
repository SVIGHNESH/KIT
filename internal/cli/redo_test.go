package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
)

// refOrUnborn returns the id refs/heads/main points at, or "" when the branch is
// unborn, so tests can assert on the ref value the way the journal records it.
func refOrUnborn(t *testing.T, wd string) string {
	t.Helper()
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ReadRef(l, "refs/heads/main")
	if errors.Is(err, repo.ErrRefNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// run dispatches a kit command and fails the test if it does not exit cleanly.
func run(t *testing.T, wd string, args ...string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, args); code != 0 {
		t.Fatalf("%v exit = %d, stderr = %q", args, code, errBuf.String())
	}
	return out.String()
}

// TestRedoReappliesUndoneCommit is the core round-trip: undoing a commit then
// redoing it must land the branch back exactly where it was, and a following
// undo must re-undo it - proving redo re-targets the forward op, not a rigid
// one-shot. The working tree is never touched throughout.
func TestRedoReappliesUndoneCommit(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	second := commitFile(t, wd, "file.txt", "two\n", "second")

	run(t, wd, "undo")
	if got := refOrUnborn(t, wd); got != first {
		t.Fatalf("after undo branch = %s, want first %s", got, first)
	}

	out := run(t, wd, "redo")
	if got := refOrUnborn(t, wd); got != second {
		t.Errorf("after redo branch = %s, want second %s", got, second)
	}
	if !strings.Contains(out, "Redid") || !strings.Contains(out, "working tree is unchanged") {
		t.Errorf("redo output = %q, want it to report the redo and reassure the tree is unchanged", out)
	}
	// The working tree was never touched by undo or redo.
	if data, _ := os.ReadFile(filepath.Join(wd, "file.txt")); string(data) != "two\n" {
		t.Errorf("working tree changed: file.txt = %q, want %q", data, "two\n")
	}

	// A redo makes the forward op live again, so undoing now re-undoes it.
	run(t, wd, "undo")
	if got := refOrUnborn(t, wd); got != first {
		t.Errorf("after undo-following-redo branch = %s, want first %s", got, first)
	}
}

// TestRedoUnwindsUndoStackLIFO verifies two undos followed by two redos walk the
// stack last-in-first-out through every intermediate id, ending exactly where it
// began.
func TestRedoUnwindsUndoStackLIFO(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	second := commitFile(t, wd, "file.txt", "two\n", "second")

	run(t, wd, "undo") // -> first
	run(t, wd, "undo") // -> unborn
	if got := refOrUnborn(t, wd); got != "" {
		t.Fatalf("after two undos branch = %s, want unborn", got)
	}

	run(t, wd, "redo") // re-apply first (most recently undone)
	if got := refOrUnborn(t, wd); got != first {
		t.Fatalf("after first redo branch = %s, want first %s", got, first)
	}
	run(t, wd, "redo") // re-apply second
	if got := refOrUnborn(t, wd); got != second {
		t.Errorf("after second redo branch = %s, want second %s", got, second)
	}

	if _, _, errBuf := dispatchFail(t, wd, "redo"); !strings.Contains(errBuf, "nothing to redo") {
		t.Errorf("third redo stderr = %q, want 'nothing to redo'", errBuf)
	}
}

// TestRedoRefusesWhenRefMoved is the safety crux mirroring TestUndoRefusesWhenRefMoved:
// a commit made after an undo moves the ref off the undone op's Old value, so redo
// must refuse and leave that new commit untouched rather than clobber it.
func TestRedoRefusesWhenRefMoved(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	run(t, wd, "undo") // main -> unborn
	// A new commit after the undo occupies the slot redo would re-apply into.
	third := commitFile(t, wd, "file.txt", "three\n", "third")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"redo"}); code == 0 {
		t.Fatal("redo should refuse when a commit has moved the ref since the undo")
	}
	if msg := errBuf.String(); !strings.Contains(msg, "refusing to redo") || !strings.Contains(msg, "has moved") {
		t.Errorf("stderr = %q, want a refusal mentioning the ref has moved", msg)
	}
	// The post-undo commit must be preserved untouched.
	if got := refOrUnborn(t, wd); got != third {
		t.Errorf("refused redo changed the ref to %s, want it left at the new commit %s", got, third)
	}
}

// TestCommitAfterRedoReparentsAndTargets is the mirror of the commit-after-undo
// case: a redo makes its forward operation live again, so committing on top of it
// builds on the re-applied commit, and a following undo targets that new commit
// (not the re-targeted old one). This pins the "I undid, changed my mind, then
// kept working" flow end to end.
func TestCommitAfterRedoReparentsAndTargets(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	second := commitFile(t, wd, "file.txt", "two\n", "second")

	run(t, wd, "undo") // main -> first
	run(t, wd, "redo") // main -> second (live again)

	// A commit now must build on the re-applied second commit.
	third := commitFile(t, wd, "file.txt", "three\n", "third")
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	c, err := readCommit(objects.NewStore(l.ObjectsDir()), third)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Parents) != 1 || c.Parents[0] != second {
		t.Fatalf("post-redo commit parents = %v, want [%s] (the re-applied commit)", c.Parents, second)
	}

	// Undoing now must reverse the new commit, returning the branch to second.
	run(t, wd, "undo")
	if got := refOrUnborn(t, wd); got != second {
		t.Errorf("branch after undoing the post-redo commit = %s, want second %s", got, second)
	}
}

// TestRedoReDeletesBranch proves redo composes with the op-agnostic journal
// machinery beyond commits: deleting a branch, undoing to restore it, then
// redoing must re-delete it (New == "" -> DeleteRef), just as the original
// deletion did.
func TestRedoReDeletesBranch(t *testing.T) {
	wd := initRepo(t)
	id := commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature")
	runBranchCmd(t, wd, "-d", "feature")

	run(t, wd, "undo") // restores refs/heads/feature at id
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repo.ReadRef(l, "refs/heads/feature"); err != nil || got != id {
		t.Fatalf("after undo feature = %s (err %v), want restored at %s", got, err, id)
	}

	run(t, wd, "redo") // re-deletes the branch
	if _, err := repo.ReadRef(l, "refs/heads/feature"); !errors.Is(err, repo.ErrRefNotFound) {
		t.Errorf("after redo feature: err = %v, want ErrRefNotFound (deleted again)", err)
	}
}

// TestRedoNothingToRedo verifies redo with no undo in effect is a clean error.
func TestRedoNothingToRedo(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	if _, _, errBuf := dispatchFail(t, wd, "redo"); !strings.Contains(errBuf, "nothing to redo") {
		t.Errorf("stderr = %q, want 'nothing to redo'", errBuf)
	}
}

// TestRedoUsage verifies the argument shape is enforced.
func TestRedoUsage(t *testing.T) {
	wd := initRepo(t)
	if _, _, errBuf := dispatchFail(t, wd, "redo", "extra"); !strings.Contains(errBuf, "usage") {
		t.Errorf("stderr = %q, want usage", errBuf)
	}
}

// dispatchFail runs a command expecting a non-zero exit and returns stdout/stderr.
func dispatchFail(t *testing.T, wd string, args ...string) (int, string, string) {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	code := Dispatch(env, args)
	if code == 0 {
		t.Fatalf("%v exit = 0, want failure", args)
	}
	return code, out.String(), errBuf.String()
}
