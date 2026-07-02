package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

// runMergeCmd runs `kit merge` with the given args and returns stdout, failing
// on a non-zero exit.
func runMergeCmd(t *testing.T, wd string, args ...string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, append([]string{"merge"}, args...)); code != 0 {
		t.Fatalf("merge %v exit = %d, stderr = %q", args, code, errBuf.String())
	}
	return out.String()
}

// refOf returns the commit id a ref points at, failing the test on any error.
func refOf(t *testing.T, wd, ref string) string {
	t.Helper()
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ReadRef(l, ref)
	if err != nil {
		t.Fatalf("read %s: %v", ref, err)
	}
	return id
}

// featureAhead sets up main at C1 with feature one commit ahead (C2), then
// leaves HEAD back on main with a clean working tree matching C1 - the exact
// precondition for a fast-forward merge of feature into main. It returns the two
// commit ids (c1 = main's tip, c2 = feature's tip).
func featureAhead(t *testing.T, wd string) (c1, c2 string) {
	t.Helper()
	writeAt(t, wd, "base.txt", "base\n")
	commitAll(t, wd, "first")
	c1 = refOf(t, wd, "refs/heads/main")

	runBranchCmd(t, wd, "feature")
	runSwitchCmd(t, wd, "feature")
	writeAt(t, wd, "feature.txt", "feat\n")
	commitAll(t, wd, "add feature")
	c2 = refOf(t, wd, "refs/heads/feature")

	runSwitchCmd(t, wd, "main")
	return c1, c2
}

// TestMergeFastForward is the core happy path: with feature one commit ahead of
// main, merging it advances main to feature's tip, materializes feature's file
// into the working tree, and records the ref move in the journal so kit undo can
// reverse it.
func TestMergeFastForward(t *testing.T) {
	wd := initRepo(t)
	c1, c2 := featureAhead(t, wd)

	out := runMergeCmd(t, wd, "feature")
	if !strings.Contains(out, "Fast-forward") {
		t.Errorf("merge output = %q, want a fast-forward note", out)
	}
	if !strings.Contains(out, "Updating") {
		t.Errorf("merge output = %q, want the Updating line", out)
	}
	if got := refOf(t, wd, "refs/heads/main"); got != c2 {
		t.Errorf("main after merge = %s, want feature tip %s", got, c2)
	}
	if got := fileContent(t, wd, "feature.txt"); got != "feat\n" {
		t.Errorf("feature.txt = %q, want it materialized by the fast-forward", got)
	}

	// The fast-forward is a journaled ref move, unlike switch: this is what makes
	// it undoable.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	if last.Op != journal.OpMerge {
		t.Errorf("last journal op = %q, want %q", last.Op, journal.OpMerge)
	}
	if len(last.Changes) != 1 || last.Changes[0].Ref != "refs/heads/main" ||
		last.Changes[0].Old != c1 || last.Changes[0].New != c2 {
		t.Errorf("merge journal change = %+v, want refs/heads/main %s->%s", last.Changes, c1, c2)
	}
}

// TestMergeAlreadyUpToDate verifies merging a branch already contained in the
// current branch's history is a no-op reported plainly, moving no ref.
func TestMergeAlreadyUpToDate(t *testing.T) {
	wd := initRepo(t)
	writeAt(t, wd, "base.txt", "base\n")
	commitAll(t, wd, "first")      // C1 on main
	runBranchCmd(t, wd, "feature") // feature pins C1
	writeAt(t, wd, "more.txt", "more\n")
	commitAll(t, wd, "second") // C2 on main; feature still C1 (an ancestor of C2)
	before := refOf(t, wd, "refs/heads/main")

	out := runMergeCmd(t, wd, "feature")
	if !strings.Contains(out, "Already up to date") {
		t.Errorf("merge output = %q, want already-up-to-date", out)
	}
	if got := refOf(t, wd, "refs/heads/main"); got != before {
		t.Errorf("main moved to %s on an up-to-date merge, want %s", got, before)
	}

	// An up-to-date merge is a true no-op: it must not journal anything, so kit
	// undo never sees a phantom merge that moved no ref.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		t.Fatal(err)
	}
	if last := entries[len(entries)-1]; last.Op == journal.OpMerge {
		t.Errorf("up-to-date merge journaled an %q entry, want no merge record", journal.OpMerge)
	}
}

// TestMergeFastForwardOverwritesModifiedFile drives the fast-forward's
// materialization through Checkout's overwrite path (not just additions):
// feature changes an existing tracked file, so after merging main's working tree
// must hold feature's version. The overwrite and delete paths are also covered by
// the switch tests, but merge calls the identical Checkout and is worth
// exercising through it directly.
func TestMergeFastForwardOverwritesModifiedFile(t *testing.T) {
	wd := initRepo(t)
	writeAt(t, wd, "base.txt", "v1\n")
	commitAll(t, wd, "first") // C1 on main: base.txt = v1
	runBranchCmd(t, wd, "feature")
	runSwitchCmd(t, wd, "feature")
	writeAt(t, wd, "base.txt", "v2\n") // modify the existing file on feature
	commitAll(t, wd, "change base")
	c2 := refOf(t, wd, "refs/heads/feature")
	runSwitchCmd(t, wd, "main") // back on main (base.txt = v1), clean

	runMergeCmd(t, wd, "feature")
	if got := refOf(t, wd, "refs/heads/main"); got != c2 {
		t.Errorf("main after merge = %s, want feature tip %s", got, c2)
	}
	if got := fileContent(t, wd, "base.txt"); got != "v2\n" {
		t.Errorf("base.txt = %q after fast-forward, want feature's v2 (overwrite path)", got)
	}
}

// TestMergeDiverged verifies merging two branches that have each committed since
// their common ancestor is refused (three-way merge is not yet supported), and
// that the refusal moves nothing.
func TestMergeDiverged(t *testing.T) {
	wd := initRepo(t)
	writeAt(t, wd, "base.txt", "base\n")
	commitAll(t, wd, "first")      // C1 on main
	runBranchCmd(t, wd, "feature") // feature pins C1

	// main diverges with its own commit.
	writeAt(t, wd, "main-only.txt", "m\n")
	commitAll(t, wd, "main change")
	mainTip := refOf(t, wd, "refs/heads/main")

	// feature diverges with its own commit.
	runSwitchCmd(t, wd, "feature")
	writeAt(t, wd, "feature-only.txt", "f\n")
	commitAll(t, wd, "feature change")
	runSwitchCmd(t, wd, "main")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "feature"}); code == 0 {
		t.Fatal("merging diverged branches should fail (three-way not supported)")
	}
	if !strings.Contains(errBuf.String(), "diverged") {
		t.Errorf("stderr = %q, want a diverged explanation", errBuf.String())
	}
	if got := refOf(t, wd, "refs/heads/main"); got != mainTip {
		t.Errorf("main moved to %s despite the refused merge, want %s", got, mainTip)
	}
}

// TestMergeFastForwardThenUndoRedo is the load-bearing test for the decision to
// journal a fast-forward. Undoing the merge moves main back to C1 but - exactly
// like undoing a commit - leaves the working tree untouched, so feature's
// content becomes uncommitted work rather than being lost; redo restores main to
// C2, and nothing is ever lost.
func TestMergeFastForwardThenUndoRedo(t *testing.T) {
	wd := initRepo(t)
	c1, c2 := featureAhead(t, wd)
	runMergeCmd(t, wd, "feature") // main C1 -> C2, working tree materializes C2

	// Undo the fast-forward.
	env, undoOut, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}
	if got := refOf(t, wd, "refs/heads/main"); got != c1 {
		t.Errorf("main after undo = %s, want %s (C1)", got, c1)
	}
	if !strings.Contains(undoOut.String(), "working tree is unchanged") {
		t.Errorf("undo output = %q, want the unchanged-tree reassurance", undoOut.String())
	}

	// The working tree still holds feature.txt: undo never touched it.
	if got := fileContent(t, wd, "feature.txt"); got != "feat\n" {
		t.Errorf("feature.txt = %q after undo, want it preserved (undo never touches the tree)", got)
	}
	// And status reports it as an uncommitted change, exactly like undoing a commit.
	env2, statusOut, _ := commitEnv(wd)
	if code := Dispatch(env2, []string{"status"}); code != 0 {
		t.Fatal("status failed")
	}
	if !strings.Contains(statusOut.String(), "feature.txt") {
		t.Errorf("status after undo = %q, want feature.txt listed as uncommitted", statusOut.String())
	}

	// Redo re-applies the fast-forward: main returns to C2.
	env3, _, errBuf3 := commitEnv(wd)
	if code := Dispatch(env3, []string{"redo"}); code != 0 {
		t.Fatalf("redo exit = %d, stderr = %q", code, errBuf3.String())
	}
	if got := refOf(t, wd, "refs/heads/main"); got != c2 {
		t.Errorf("main after redo = %s, want %s (C2)", got, c2)
	}
	// feature still points at C2 throughout: nothing was ever lost.
	if got := refOf(t, wd, "refs/heads/feature"); got != c2 {
		t.Errorf("feature = %s, want it still at %s", got, c2)
	}
}

// TestMergeRefusesDirtyTree verifies a fast-forward - which materializes the
// working tree - refuses when there are uncommitted changes, leaving the branch
// and the working tree byte-for-byte unchanged, the same safety property switch
// has.
func TestMergeRefusesDirtyTree(t *testing.T) {
	wd := initRepo(t)
	c1, _ := featureAhead(t, wd) // on main at C1, clean

	writeFile(t, wd, "base.txt", "uncommitted\n") // dirty the tree

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "feature"}); code == 0 {
		t.Fatal("fast-forward merge with a dirty tree should refuse")
	}
	if !strings.Contains(errBuf.String(), "uncommitted changes") {
		t.Errorf("stderr = %q, want the uncommitted-changes refusal", errBuf.String())
	}
	if got := refOf(t, wd, "refs/heads/main"); got != c1 {
		t.Errorf("main moved to %s despite the refusal, want %s", got, c1)
	}
	if got := fileContent(t, wd, "base.txt"); got != "uncommitted\n" {
		t.Errorf("base.txt = %q, want the uncommitted edit preserved", got)
	}
}

// TestMergeDetachedHead verifies merging with a detached HEAD is refused: there
// is no branch to advance.
func TestMergeDetachedHead(t *testing.T) {
	wd := initRepo(t)
	_, c2 := featureAhead(t, wd)

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.HeadFile(), []byte(c2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "feature"}); code == 0 {
		t.Fatal("merging on a detached HEAD should fail")
	}
	if !strings.Contains(errBuf.String(), "detached") {
		t.Errorf("stderr = %q, want the detached-HEAD refusal", errBuf.String())
	}
}

// TestMergeIntoItself verifies merging the current branch into itself is refused
// with a clear message rather than a confusing no-op.
func TestMergeIntoItself(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "main"}); code == 0 {
		t.Fatal("merging a branch into itself should fail")
	}
	if !strings.Contains(errBuf.String(), "into itself") {
		t.Errorf("stderr = %q, want the into-itself refusal", errBuf.String())
	}
}

// TestMergeUnknownBranch verifies merging a nonexistent branch fails helpfully.
func TestMergeUnknownBranch(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "nope"}); code == 0 {
		t.Fatal("merging a nonexistent branch should fail")
	}
	if !strings.Contains(errBuf.String(), "no branch named") {
		t.Errorf("stderr = %q, want the missing-branch explanation", errBuf.String())
	}
}

// TestMergeUnbornCurrentBranch verifies merging into a current branch with no
// commits is refused. Undoing the root commit un-borns main while HEAD stays on
// it and feature still points at that commit, which reaches this state.
func TestMergeUnbornCurrentBranch(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first") // C1 on main
	runBranchCmd(t, wd, "feature")                   // feature pins C1

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	env2, _, errBuf2 := commitEnv(wd)
	if code := Dispatch(env2, []string{"merge", "feature"}); code == 0 {
		t.Fatal("merging into an unborn current branch should fail")
	}
	if !strings.Contains(errBuf2.String(), "no commits yet") {
		t.Errorf("stderr = %q, want the unborn-current-branch explanation", errBuf2.String())
	}
}

// TestMergeUsage verifies the wrong number of arguments is a usage error.
func TestMergeUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge"}); code == 0 {
		t.Fatal("merge with no branch should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}

// TestMergeRejectsInvalidName verifies an illegal branch name is refused before
// any filesystem access, the same traversal-proof validation kit branch uses.
func TestMergeRejectsInvalidName(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"merge", "../../../evil"}); code == 0 {
		t.Fatal("merging an illegal branch name should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}
}

// TestMergeJournalShowsFastForward verifies the fast-forward appears in the
// operation journal and is marked as the next undo target - the honest-reflog
// property, now covering merges too.
func TestMergeJournalShowsFastForward(t *testing.T) {
	wd := initRepo(t)
	featureAhead(t, wd)
	runMergeCmd(t, wd, "feature")

	env, out, _ := commitEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatal("journal failed")
	}
	if !strings.Contains(out.String(), "merge feature into main") {
		t.Errorf("journal = %q, want the merge summary", out.String())
	}
	if !strings.Contains(out.String(), "kit undo will reverse this") {
		t.Errorf("journal = %q, want the merge marked as the next undo target", out.String())
	}
}
