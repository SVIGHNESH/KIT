package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

// runBranchCmd runs `kit branch` with the given args and returns stdout, failing
// on a non-zero exit.
func runBranchCmd(t *testing.T, wd string, args ...string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, append([]string{"branch"}, args...)); code != 0 {
		t.Fatalf("branch %v exit = %d, stderr = %q", args, code, errBuf.String())
	}
	return out.String()
}

// TestBranchListShowsUnbornCurrent verifies that in a fresh repo - on a branch
// with no commits yet - `kit branch` still shows the current branch, marked,
// where git would print nothing and leave you guessing which branch you are on.
func TestBranchListShowsUnbornCurrent(t *testing.T) {
	wd := initRepo(t)
	out := runBranchCmd(t, wd)
	if !strings.Contains(out, "* main") {
		t.Errorf("branch = %q, want the current branch marked with *", out)
	}
	if !strings.Contains(out, "no commits yet") {
		t.Errorf("branch = %q, want the unborn branch noted", out)
	}
}

// TestBranchListMarksCurrentAndSorts verifies the created branches are listed
// sorted, with only the checked-out branch marked by "*".
func TestBranchListMarksCurrentAndSorts(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "zebra")
	runBranchCmd(t, wd, "alpha")

	out := runBranchCmd(t, wd)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	want := []string{"  alpha", "* main", "  zebra"}
	if len(lines) != len(want) {
		t.Fatalf("branch listing = %q, want %d lines", out, len(want))
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d = %q, want %q", i, lines[i], w)
		}
	}
}

// TestBranchCreatePointsAtHead verifies a created branch is a new ref pointing
// at the same commit HEAD resolves to, and that HEAD is left unchanged - branch
// creates, it does not switch.
func TestBranchCreatePointsAtHead(t *testing.T) {
	wd := initRepo(t)
	head := commitFile(t, wd, "file.txt", "one\n", "first")

	out := runBranchCmd(t, wd, "feature/login")
	if !strings.Contains(out, "Created branch feature/login") {
		t.Errorf("branch create = %q, want a confirmation", out)
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.ReadRef(l, "refs/heads/feature/login")
	if err != nil {
		t.Fatalf("new branch ref: %v", err)
	}
	if got != head {
		t.Errorf("new branch points at %s, want HEAD %s", got, head)
	}
	// HEAD must still name the original branch - creating a branch does not move
	// onto it.
	h, err := repo.ReadHead(l)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Symbolic || h.Ref != "refs/heads/main" {
		t.Errorf("HEAD = %+v, want it still on refs/heads/main", h)
	}
}

// TestBranchCreateRejectsDuplicate verifies creating an existing branch fails
// rather than silently moving it.
func TestBranchCreateRejectsDuplicate(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "dup")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "dup"}); code == 0 {
		t.Fatal("creating a duplicate branch should fail")
	}
	if !strings.Contains(errBuf.String(), "already exists") {
		t.Errorf("stderr = %q, want 'already exists'", errBuf.String())
	}
}

// TestBranchCreateRejectsUnbornHead verifies you cannot create a branch before
// the first commit: there is no commit to point at.
func TestBranchCreateRejectsUnbornHead(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "early"}); code == 0 {
		t.Fatal("creating a branch on an unborn branch should fail")
	}
	if !strings.Contains(errBuf.String(), "before the first commit") {
		t.Errorf("stderr = %q, want the unborn-HEAD explanation", errBuf.String())
	}
}

// TestBranchCreateRejectsInvalidName verifies an illegal name is refused with a
// descriptive error.
func TestBranchCreateRejectsInvalidName(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "bad name"}); code == 0 {
		t.Fatal("creating a branch with an illegal name should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}
}

// TestBranchCreateCannotEscapeMeta is the load-bearing security test: a path
// traversal name must be rejected and must not write any ref outside
// refs/heads. It exercises the whole command, not just the validator, so a
// future refactor that forgets to validate before writing is caught here.
func TestBranchCreateCannotEscapeMeta(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "../../../evil"}); code == 0 {
		t.Fatal("a traversal branch name should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	// Only the born branch from the commit should exist - no stray ref was created.
	names, err := repo.ListBranches(l)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "main" {
		t.Errorf("branches = %v, want only [main] after a rejected traversal", names)
	}
	// And the location the traversal would have written to (wd/evil, outside .kit)
	// must not exist.
	if _, err := os.Stat(filepath.Join(wd, "evil")); !os.IsNotExist(err) {
		t.Errorf("a file escaped to %q; traversal was not contained", filepath.Join(wd, "evil"))
	}
}

// TestBranchCreateCannotClobberMetaFiles pins the worst outcome the validator
// prevents: a name like "../../HEAD" resolves to .kit/HEAD - inside .kit but
// outside refs/heads - so a write-then-validate bug (or a weakened ".." check)
// would corrupt HEAD rather than drop a harmless file in the working tree. The
// escape-into-worktree test cannot observe this, so assert HEAD is byte-identical
// after the rejected attempt.
func TestBranchCreateCannotClobberMetaFiles(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(l.HeadFile())
	if err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "../../HEAD"}); code == 0 {
		t.Fatal("a name resolving to .kit/HEAD should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}

	after, err := os.ReadFile(l.HeadFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("HEAD changed from %q to %q; traversal clobbered a metadata file", before, after)
	}
}

// TestBranchDeleteRemovesRefAndJournals verifies the happy path: deleting a
// branch we are not on removes its ref, leaves HEAD untouched, records the
// deletion in the operation journal, and tells the user it can be undone.
func TestBranchDeleteRemovesRefAndJournals(t *testing.T) {
	wd := initRepo(t)
	id := commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature")

	out := runBranchCmd(t, wd, "-d", "feature")
	if !strings.Contains(out, "Deleted branch feature") {
		t.Errorf("delete output = %q, want a confirmation", out)
	}
	if !strings.Contains(out, "kit undo") {
		t.Errorf("delete output = %q, want it to mention undo", out)
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadRef(l, "refs/heads/feature"); !errors.Is(err, repo.ErrRefNotFound) {
		t.Errorf("branch after delete: err = %v, want ErrRefNotFound (gone)", err)
	}
	// HEAD must be untouched - deleting another branch never moves you.
	h, err := repo.ReadHead(l)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Symbolic || h.Ref != "refs/heads/main" {
		t.Errorf("HEAD = %+v, want it still on refs/heads/main", h)
	}

	// The deletion must be recorded so undo can see it, capturing the old id.
	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	if last.Op != journal.OpBranchDelete {
		t.Fatalf("last journal op = %q, want %q", last.Op, journal.OpBranchDelete)
	}
	if len(last.Changes) != 1 || last.Changes[0].Ref != "refs/heads/feature" ||
		last.Changes[0].Old != id || last.Changes[0].New != "" {
		t.Errorf("journal change = %+v, want feature %s -> (deleted)", last.Changes, id)
	}
}

// TestBranchDeleteUndoRestores is the differentiator: git needs -D and reflog
// gymnastics to recover a deleted branch, while kit makes deletion safe by
// making it undoable. Deleting a branch then running kit undo must bring it
// back at exactly the commit it held.
func TestBranchDeleteUndoRestores(t *testing.T) {
	wd := initRepo(t)
	id := commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature")
	runBranchCmd(t, wd, "-d", "feature")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.ReadRef(l, "refs/heads/feature")
	if err != nil {
		t.Fatalf("branch after undoing its deletion: %v, want it restored", err)
	}
	if got != id {
		t.Errorf("restored branch points at %s, want the original %s", got, id)
	}
}

// TestBranchDeleteUndoRefusesWhenRecreated proves the restore stays safe: if the
// deleted name has been re-created before the undo, restoring it would clobber a
// branch the user deliberately made, so undo must refuse. This is the delete
// analog of undo's ref-moved refusal, and it falls out of the same safety check:
// the deletion journaled New = "" (gone), but the ref now exists again.
func TestBranchDeleteUndoRefusesWhenRecreated(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature")
	runBranchCmd(t, wd, "-d", "feature")
	// Re-create the branch. Creation is not journaled, so the deletion is still
	// the newest recorded operation - but the ref exists again, so its current
	// value no longer matches the deletion's recorded New ("").
	runBranchCmd(t, wd, "feature")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code == 0 {
		t.Fatal("undo should refuse to restore a name that has been re-created")
	}
	if msg := errBuf.String(); !strings.Contains(msg, "refusing to undo") || !strings.Contains(msg, "has moved") {
		t.Errorf("stderr = %q, want a refusal mentioning the ref has moved", msg)
	}

	// The re-created branch must be left exactly as the user made it.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.ReadRef(l, "refs/heads/feature"); got != first {
		t.Errorf("refused undo changed feature to %s, want it left at %s", got, first)
	}
}

// TestBranchDeleteRefusesCurrent verifies you cannot delete the branch you are
// on: it would strand HEAD on a ref that no longer exists.
func TestBranchDeleteRefusesCurrent(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d", "main"}); code == 0 {
		t.Fatal("deleting the current branch should fail")
	}
	if !strings.Contains(errBuf.String(), "current branch") {
		t.Errorf("stderr = %q, want a current-branch refusal", errBuf.String())
	}
	// main must still be there.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadRef(l, "refs/heads/main"); err != nil {
		t.Errorf("main was removed by a refused delete: %v", err)
	}
}

// TestBranchDeleteRejectsMissing verifies deleting a branch that does not exist
// is a clear error, not a silent no-op that hides a typo.
func TestBranchDeleteRejectsMissing(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d", "ghost"}); code == 0 {
		t.Fatal("deleting a nonexistent branch should fail")
	}
	if !strings.Contains(errBuf.String(), "does not exist") {
		t.Errorf("stderr = %q, want 'does not exist'", errBuf.String())
	}
}

// TestBranchDeleteCannotClobberMetaFiles is the load-bearing security test for
// the removal sink: kit branch -d ../../HEAD resolves to .kit/HEAD, and a
// validate-after-remove bug would delete it. Assert the command errors AND that
// .kit/HEAD still exists - "returns an error" alone does not prove the file was
// not removed, which is the part that matters.
func TestBranchDeleteCannotClobberMetaFiles(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d", "../../HEAD"}); code == 0 {
		t.Fatal("a name resolving to .kit/HEAD should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}
	if _, err := os.Stat(l.HeadFile()); err != nil {
		t.Errorf(".kit/HEAD was removed by a traversal delete: %v", err)
	}
}

// TestBranchDeleteSlashNameFreesTheName drives the whole command to prove a
// slash-named branch can be deleted and its name segment reused: deleting
// "feature/login" must not leave a "feature" directory that blocks a later plain
// branch named "feature". This is the user-facing form of the namespace-pruning
// guarantee.
func TestBranchDeleteSlashNameFreesTheName(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature/login")
	runBranchCmd(t, wd, "-d", "feature/login")

	// Creating a plain "feature" branch must now succeed, not fail with a stale
	// "is a directory" error from the leftover parent.
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "feature"}); code != 0 {
		t.Fatalf("branch feature after deleting feature/login exit = %d, stderr = %q", code, errBuf.String())
	}
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadRef(l, "refs/heads/feature"); err != nil {
		t.Errorf("branch 'feature' was not created after freeing the name: %v", err)
	}
}

// TestBranchDeleteAbortsWhenJournalWriteFails locks this iteration's load-bearing
// ordering decision: for a deletion the journal entry is the precondition for
// safety (the branch's recoverability lives entirely in it), so if it cannot be
// written the branch must NOT be deleted - unlike a commit, whose object is
// durable on its own. Turning .kit/journal into a directory forces
// journal.Append to fail; the branch must survive, or "run kit undo to bring it
// back" would be a lie.
func TestBranchDeleteAbortsWhenJournalWriteFails(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	runBranchCmd(t, wd, "feature")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the journal file with a directory so any append fails.
	if err := os.Remove(l.JournalFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(l.JournalFile(), 0o755); err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d", "feature"}); code == 0 {
		t.Fatal("delete should fail when the deletion cannot be journaled")
	}
	if !strings.Contains(errBuf.String(), "not deleted") {
		t.Errorf("stderr = %q, want it to say the branch was not deleted", errBuf.String())
	}
	// The branch must survive: a deletion we could not record must not happen.
	if _, err := repo.ReadRef(l, "refs/heads/feature"); err != nil {
		t.Errorf("branch was deleted despite the journal write failing: %v", err)
	}
}

// TestBranchDeleteUsage verifies -d requires exactly one name.
func TestBranchDeleteUsage(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d"}); code == 0 {
		t.Fatal("branch -d without a name should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}

// TestBranchListDetachedHeadMarksNothing verifies that with a detached HEAD
// there is no current branch, so no line is marked with "*".
func TestBranchListDetachedHeadMarksNothing(t *testing.T) {
	wd := initRepo(t)
	id := commitFile(t, wd, "file.txt", "one\n", "first")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.HeadFile(), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := runBranchCmd(t, wd)
	if strings.Contains(out, "*") {
		t.Errorf("branch = %q, want nothing marked current on a detached HEAD", out)
	}
	if !strings.Contains(out, "main") {
		t.Errorf("branch = %q, want the born branch still listed", out)
	}
}

// TestBranchUsage verifies too many arguments is a usage error.
func TestBranchUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "a", "b"}); code == 0 {
		t.Fatal("branch with two names should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
