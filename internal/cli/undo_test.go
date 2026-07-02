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

// commitFile writes name with content and commits it with the given message,
// returning the resulting commit id from refs/heads/main.
func commitFile(t *testing.T, wd, name, content, message string) string {
	t.Helper()
	writeFile(t, wd, name, content)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", message}); code != 0 {
		t.Fatalf("commit %q exit = %d, stderr = %q", message, code, errBuf.String())
	}
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestUndoMovesBranchBackKeepsWorkingTree is the core happy path: undoing the
// most recent commit returns the branch to its parent while leaving the working
// tree exactly as it was - the safety property that distinguishes kit undo from
// git reset --hard.
func TestUndoMovesBranchBackKeepsWorkingTree(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Errorf("branch after undo = %s, want first commit %s", got, first)
	}

	// The working tree must be untouched: the file still holds the second
	// snapshot's content even though its commit was undone.
	data, err := os.ReadFile(filepath.Join(wd, "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "two\n" {
		t.Errorf("working tree changed by undo: file.txt = %q, want %q", data, "two\n")
	}
	if !strings.Contains(out.String(), "working tree is unchanged") {
		t.Errorf("undo output = %q, want it to reassure the tree is unchanged", out.String())
	}
}

// TestUndoRootCommitUnbornsBranch verifies undoing the first commit returns the
// branch to its unborn state rather than leaving a dangling ref.
func TestUndoRootCommitUnbornsBranch(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "only\n", "root")

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadRef(l, "refs/heads/main"); !errors.Is(err, repo.ErrRefNotFound) {
		t.Errorf("branch after undoing root commit: err = %v, want ErrRefNotFound (unborn)", err)
	}
	if !strings.Contains(out.String(), "unborn") {
		t.Errorf("undo output = %q, want mention of unborn", out.String())
	}
}

// TestUndoRepeatedWalksHistoryBackward verifies two consecutive undos reverse
// two commits in reverse order (not that the second undo redoes the first).
func TestUndoRepeatedWalksHistoryBackward(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("first undo exit = %d, stderr = %q", code, errBuf.String())
	}
	got, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Fatalf("after first undo branch = %s, want %s", got, first)
	}

	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("second undo exit = %d, stderr = %q", code, errBuf.String())
	}
	if _, err := repo.ReadRef(l, "refs/heads/main"); !errors.Is(err, repo.ErrRefNotFound) {
		t.Errorf("after second undo: err = %v, want ErrRefNotFound (unborn)", err)
	}
}

// TestCommitAfterUndoReparentsAndRejournals verifies the full interaction: a
// commit made after an undo builds on the un-undone parent, and a following undo
// targets that new commit (not the one already undone).
func TestCommitAfterUndoReparentsAndRejournals(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	// A new commit after the undo must build on the first commit, not the undone
	// second one.
	third := commitFile(t, wd, "file.txt", "three\n", "third")
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	c, err := readCommit(objects.NewStore(l.ObjectsDir()), third)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Parents) != 1 || c.Parents[0] != first {
		t.Fatalf("third commit parents = %v, want [%s]", c.Parents, first)
	}

	// Undoing now must reverse the third commit (the newest live op), returning
	// the branch to the first commit.
	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("second undo exit = %d, stderr = %q", code, errBuf.String())
	}
	if got, _ := repo.ReadRef(l, "refs/heads/main"); got != first {
		t.Errorf("branch after undoing the post-undo commit = %s, want %s", got, first)
	}
}

// TestUndoRefusesWhenRefMoved is the load-bearing safety test: if a ref has
// moved out from under the last journaled operation, undo must refuse rather
// than clobber the newer state.
func TestUndoRefusesWhenRefMoved(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	second := commitFile(t, wd, "file.txt", "two\n", "second")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an un-journaled ref move: point the branch back at the first
	// commit behind the journal's back. The journal still records the second
	// commit as the last op (main: first -> second), so its recorded New no
	// longer matches reality.
	if err := repo.UpdateRef(l, "refs/heads/main", first); err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code == 0 {
		t.Fatal("undo should refuse when the ref moved out from under the journaled op")
	}
	if msg := errBuf.String(); !strings.Contains(msg, "refusing to undo") || !strings.Contains(msg, "has moved") {
		t.Errorf("stderr = %q, want a refusal mentioning the ref has moved", msg)
	}
	// The un-journaled state must be preserved, not reverted.
	if got, _ := repo.ReadRef(l, "refs/heads/main"); got != first {
		t.Errorf("refused undo changed the ref to %s, want it left at %s; second was %s", got, first, second)
	}
}

// TestUndoNothingToUndo verifies undo on a repository with no recorded
// operations is a clean error, not a crash.
func TestUndoNothingToUndo(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code == 0 {
		t.Fatal("undo with an empty journal should fail")
	}
	if !strings.Contains(errBuf.String(), "nothing to undo") {
		t.Errorf("stderr = %q, want 'nothing to undo'", errBuf.String())
	}
}

// TestUndoUsage verifies the argument shape is enforced.
func TestUndoUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo", "extra"}); code == 0 {
		t.Fatal("undo with extra args should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
