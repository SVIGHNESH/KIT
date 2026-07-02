package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/repo"
)

// runSwitchCmd runs `kit switch` with the given args and returns stdout, failing
// on a non-zero exit.
func runSwitchCmd(t *testing.T, wd string, args ...string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, append([]string{"switch"}, args...)); code != 0 {
		t.Fatalf("switch %v exit = %d, stderr = %q", args, code, errBuf.String())
	}
	return out.String()
}

// writeAt writes a file at a (possibly nested) forward-slash path, creating the
// parent directories - the plain writeFile helper does not.
func writeAt(t *testing.T, wd, rel, content string) {
	t.Helper()
	full := filepath.Join(wd, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitAll commits the whole working tree with the given message (unlike
// commitFile, it does not write a file first), for building multi-file commits.
func commitAll(t *testing.T, wd, message string) {
	t.Helper()
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", message}); code != 0 {
		t.Fatalf("commit %q exit = %d, stderr = %q", message, code, errBuf.String())
	}
}

func fileContent(t *testing.T, wd, rel string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(wd, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(got)
}

func headOf(t *testing.T, wd string) repo.Head {
	t.Helper()
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.ReadHead(l)
	if err != nil {
		t.Fatal(err)
	}
	return head
}

// TestSwitchMaterializesTargetTree is the core happy path: switching to a branch
// makes the working tree match that branch's commit - writing files it has,
// deleting files it does not - and moves HEAD. Switching back restores the other
// side, proving the materialization is symmetric.
func TestSwitchMaterializesTargetTree(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first") // C1 on main
	runBranchCmd(t, wd, "feature")                   // feature pins C1

	// Diverge main: change base.txt and add new.txt, then commit C2.
	writeFile(t, wd, "base.txt", "changed\n")
	writeFile(t, wd, "new.txt", "new\n")
	commitAll(t, wd, "second")

	out := runSwitchCmd(t, wd, "feature")
	if !strings.Contains(out, "Switched to branch feature") {
		t.Errorf("switch output = %q, want a confirmation", out)
	}
	// feature is C1: base.txt is the original and new.txt does not exist.
	if got := fileContent(t, wd, "base.txt"); got != "base\n" {
		t.Errorf("base.txt = %q, want the feature (C1) content", got)
	}
	if _, err := os.Stat(filepath.Join(wd, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("new.txt still present after switching to feature (err=%v)", err)
	}
	if h := headOf(t, wd); !h.Symbolic || h.Ref != "refs/heads/feature" {
		t.Errorf("HEAD = %+v, want it on refs/heads/feature", h)
	}

	// Switching back restores main's divergent state.
	runSwitchCmd(t, wd, "main")
	if got := fileContent(t, wd, "base.txt"); got != "changed\n" {
		t.Errorf("base.txt = %q, want main (C2) content after switching back", got)
	}
	if got := fileContent(t, wd, "new.txt"); got != "new\n" {
		t.Errorf("new.txt = %q, want it recreated after switching back to main", got)
	}
	if h := headOf(t, wd); !h.Symbolic || h.Ref != "refs/heads/main" {
		t.Errorf("HEAD = %+v, want it back on refs/heads/main", h)
	}
}

// TestSwitchRefusesDirtyTree is the load-bearing safety test: switching with
// uncommitted changes would overwrite them, so switch must refuse - and the
// proof of "safe" is that after the refusal both the working tree and HEAD are
// byte-for-byte unchanged, exactly like undo's refusal test.
func TestSwitchRefusesDirtyTree(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first") // C1 on main
	runBranchCmd(t, wd, "feature")                   // a branch to switch to

	// Leave an uncommitted edit in the working tree.
	writeFile(t, wd, "base.txt", "uncommitted edit\n")

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	headBefore, err := os.ReadFile(l.HeadFile())
	if err != nil {
		t.Fatal(err)
	}
	fileBefore := fileContent(t, wd, "base.txt")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"switch", "feature"}); code == 0 {
		t.Fatal("switching with a dirty working tree should refuse")
	}
	if !strings.Contains(errBuf.String(), "uncommitted changes") {
		t.Errorf("stderr = %q, want the uncommitted-changes refusal", errBuf.String())
	}

	// Nothing moved: HEAD and the working file are exactly as they were.
	headAfter, err := os.ReadFile(l.HeadFile())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(headBefore, headAfter) {
		t.Errorf("HEAD changed from %q to %q despite the refusal", headBefore, headAfter)
	}
	if got := fileContent(t, wd, "base.txt"); got != fileBefore {
		t.Errorf("working tree changed to %q despite the refusal (was %q)", got, fileBefore)
	}
}

// TestSwitchPrunesEmptyDirsAndSparesRoot verifies that when switching deletes a
// deeply nested file, the emptied directories are pruned, while the repository
// root, .kit, and sibling files survive.
func TestSwitchPrunesEmptyDirsAndSparesRoot(t *testing.T) {
	wd := initRepo(t)
	writeAt(t, wd, "keep.txt", "keep\n")
	writeAt(t, wd, "sub/deep/file.txt", "deep\n")
	commitAll(t, wd, "first") // C1 on main: keep.txt + sub/deep/file.txt
	runBranchCmd(t, wd, "feature")

	// On main, remove the nested file and commit C2 (tree is just keep.txt).
	if err := os.Remove(filepath.Join(wd, "sub", "deep", "file.txt")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, wd, "second")

	// Switch to feature: the nested file comes back.
	runSwitchCmd(t, wd, "feature")
	if got := fileContent(t, wd, "sub/deep/file.txt"); got != "deep\n" {
		t.Errorf("sub/deep/file.txt = %q, want it restored on feature", got)
	}

	// Switch to main: the nested file is deleted and its directories pruned.
	runSwitchCmd(t, wd, "main")
	if _, err := os.Stat(filepath.Join(wd, "sub")); !os.IsNotExist(err) {
		t.Errorf("sub/ survived (err=%v); the emptied directories were not pruned", err)
	}
	// The root, .kit, and the surviving sibling must be untouched by pruning.
	if got := fileContent(t, wd, "keep.txt"); got != "keep\n" {
		t.Errorf("keep.txt = %q, want it untouched", got)
	}
	if _, err := os.Stat(filepath.Join(wd, ".kit")); err != nil {
		t.Errorf(".kit was harmed by pruning: %v", err)
	}
	if _, err := os.Stat(wd); err != nil {
		t.Errorf("repository root was harmed by pruning: %v", err)
	}
}

// TestSwitchRestoresExecBit verifies a mode-only difference is materialized: a
// file executable on the target but plain on disk gets its execute bit restored.
func TestSwitchRestoresExecBit(t *testing.T) {
	wd := initRepo(t)
	script := filepath.Join(wd, "script.sh")
	if err := os.WriteFile(script, []byte("echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(script); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}
	commitAll(t, wd, "exec") // C1 on main: script.sh is executable
	runBranchCmd(t, wd, "feature")

	// On main, drop the execute bit (content unchanged) and commit C2.
	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, wd, "plain")

	// Switching to feature must bring the execute bit back.
	runSwitchCmd(t, wd, "feature")
	info, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("switch did not restore the execute bit: mode = %v", info.Mode())
	}
	if got := fileContent(t, wd, "script.sh"); got != "echo hi\n" {
		t.Errorf("script.sh content = %q, want it preserved across the mode change", got)
	}
}

// TestSwitchFromDetachedHead verifies switch works when HEAD is detached: the
// working tree is compared against the detached commit, and switching attaches
// HEAD to the chosen branch. This is the from-detached direction (kit cannot yet
// commit on a detached HEAD, but it can leave one by switching to a branch).
func TestSwitchFromDetachedHead(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first") // C1 on main
	runBranchCmd(t, wd, "feature")                   // feature pins C1
	writeFile(t, wd, "base.txt", "changed\n")
	commitAll(t, wd, "second") // C2 on main

	// Detach HEAD directly at C2, leaving the working tree matching C2.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.HeadFile(), []byte(c2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Switching to feature (C1) must materialize its tree and attach HEAD to it.
	runSwitchCmd(t, wd, "feature")
	if got := fileContent(t, wd, "base.txt"); got != "base\n" {
		t.Errorf("base.txt = %q, want the feature (C1) content after switching off a detached HEAD", got)
	}
	if h := headOf(t, wd); !h.Symbolic || h.Ref != "refs/heads/feature" {
		t.Errorf("HEAD = %+v, want it attached to refs/heads/feature", h)
	}
}

// TestSwitchConservativelyRefusesAfterUndo pins a deliberately conservative
// corner: after kit undo un-borns the current branch, the working tree still
// holds files that branch no longer records, so switch treats them as
// uncommitted and refuses - even when the target branch happens to hold exactly
// those files. The safety check compares the working tree against the *current*
// commit, never the target, so it errs toward refusing (never toward silently
// overwriting). Refining it to compare against the target is future work; until
// then this behavior is intended, and the fix from the user's side is to commit
// (or undo) first.
func TestSwitchConservativelyRefusesAfterUndo(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "app.txt", "v1\n", "C1") // root commit on main
	runBranchCmd(t, wd, "feature")             // feature pins C1

	// Undo un-borns main but leaves the working tree exactly as it was.
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	// feature is identical to what is on disk, yet switch still refuses because
	// main (now unborn) does not record these files.
	env2, _, errBuf2 := commitEnv(wd)
	if code := Dispatch(env2, []string{"switch", "feature"}); code == 0 {
		t.Fatal("switch after un-borning the branch should conservatively refuse")
	}
	if !strings.Contains(errBuf2.String(), "uncommitted changes") {
		t.Errorf("stderr = %q, want the uncommitted-changes refusal", errBuf2.String())
	}
	// The refusal left everything as it was: HEAD still on the unborn main, file intact.
	if h := headOf(t, wd); !h.Symbolic || h.Ref != "refs/heads/main" {
		t.Errorf("HEAD = %+v, want it still on refs/heads/main", h)
	}
	if got := fileContent(t, wd, "app.txt"); got != "v1\n" {
		t.Errorf("app.txt = %q, want it untouched by the refusal", got)
	}
}

// TestSwitchUnknownBranch verifies switching to a branch that does not exist
// fails with a helpful message and leaves HEAD where it was.
func TestSwitchUnknownBranch(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"switch", "nope"}); code == 0 {
		t.Fatal("switching to a nonexistent branch should fail")
	}
	if !strings.Contains(errBuf.String(), "no branch named") {
		t.Errorf("stderr = %q, want the missing-branch explanation", errBuf.String())
	}
	if h := headOf(t, wd); !h.Symbolic || h.Ref != "refs/heads/main" {
		t.Errorf("HEAD = %+v, want it left on refs/heads/main", h)
	}
}

// TestSwitchAlreadyOnBranch verifies switching to the branch you are already on
// is a no-op success, reported plainly.
func TestSwitchAlreadyOnBranch(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	out := runSwitchCmd(t, wd, "main")
	if !strings.Contains(out, "Already on branch main") {
		t.Errorf("switch output = %q, want the already-on-branch note", out)
	}
}

// TestSwitchRejectsInvalidName verifies an illegal branch name is refused before
// any filesystem access, the same traversal-proof validation kit branch uses.
func TestSwitchRejectsInvalidName(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "base.txt", "base\n", "first")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"switch", "../../../evil"}); code == 0 {
		t.Fatal("switching to an illegal branch name should fail")
	}
	if !strings.Contains(errBuf.String(), "branch name") {
		t.Errorf("stderr = %q, want a branch-name error", errBuf.String())
	}
}

// TestSwitchUsage verifies the wrong number of arguments is a usage error.
func TestSwitchUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"switch"}); code == 0 {
		t.Fatal("switch with no branch should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
