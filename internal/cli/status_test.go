package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/repo"
)

// runStatusCmd runs `kit status` and returns its stdout, failing on a non-zero
// exit.
func runStatusCmd(t *testing.T, wd string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"status"}); code != 0 {
		t.Fatalf("status exit = %d, stderr = %q", code, errBuf.String())
	}
	return out.String()
}

// TestStatusUnbornBranchListsEveryFileAsNew verifies that in a fresh repo with
// no commits, every working-tree file is reported as new under one heading -
// kit's single-list answer to git's staged/unstaged/untracked split.
func TestStatusUnbornBranchListsEveryFileAsNew(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "a.txt", "one\n")
	if err := os.MkdirAll(filepath.Join(wd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, wd, "sub/b.txt", "two\n")

	out := runStatusCmd(t, wd)
	if !strings.Contains(out, "no commits yet") {
		t.Errorf("status = %q, want it to note the branch is unborn", out)
	}
	for _, want := range []string{"new:", "a.txt", "sub/b.txt"} {
		if !strings.Contains(out, want) {
			t.Errorf("status = %q, want it to contain %q", out, want)
		}
	}
	if strings.Contains(out, "deleted:") || strings.Contains(out, "modified:") {
		t.Errorf("status = %q, want only new files on an unborn branch", out)
	}
}

// TestStatusCleanAfterCommit verifies that a working tree matching the last
// commit reports nothing to commit, not an empty section.
func TestStatusCleanAfterCommit(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "hello\n", "first")

	out := runStatusCmd(t, wd)
	if !strings.Contains(out, "On branch main") {
		t.Errorf("status = %q, want the branch line", out)
	}
	if !strings.Contains(out, "matches the last commit") {
		t.Errorf("status = %q, want the clean message", out)
	}
	if strings.Contains(out, "new:") || strings.Contains(out, "modified:") || strings.Contains(out, "deleted:") {
		t.Errorf("status = %q, want no change lines when clean", out)
	}
}

// TestStatusDetectsAddModifyDelete is the core diff: after a commit, a changed
// file, a new file, and a removed file must each be classified correctly.
func TestStatusDetectsAddModifyDelete(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "keep.txt", "v1\n", "first")
	commitFile(t, wd, "gone.txt", "v1\n", "second")

	// Mutate the working tree after the last commit: change keep.txt, add a file
	// that has never been committed, and delete gone.txt. (commit snapshots the
	// whole tree, so a genuinely new file must be created after the last commit.)
	writeFile(t, wd, "keep.txt", "v2\n")
	writeFile(t, wd, "extra.txt", "v1\n")
	if err := os.Remove(filepath.Join(wd, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	out := runStatusCmd(t, wd)
	for _, want := range []string{
		"modified: keep.txt",
		"new:      extra.txt",
		"deleted:  gone.txt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status = %q, want a line %q", out, want)
		}
	}
}

// TestStatusDetectsModeOnlyChange verifies that flipping a file to executable,
// with identical content, is reported as modified - kit compares mode as well as
// content id.
func TestStatusDetectsModeOnlyChange(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "run.sh", "#!/bin/sh\n", "first")

	path := filepath.Join(wd, "run.sh")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}

	out := runStatusCmd(t, wd)
	if !strings.Contains(out, "modified: run.sh") {
		t.Errorf("status = %q, want run.sh reported as modified after a mode-only change", out)
	}
}

// TestStatusReportsSkipped verifies a symlink is surfaced under the skipped
// section rather than silently ignored, keeping status honest about what a
// commit would leave out.
func TestStatusReportsSkipped(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "real.txt", "x\n", "first")
	if err := os.Symlink("real.txt", filepath.Join(wd, "link.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	out := runStatusCmd(t, wd)
	if !strings.Contains(out, "Skipped") || !strings.Contains(out, "link.txt") {
		t.Errorf("status = %q, want a skipped section listing link.txt", out)
	}
}

// TestStatusDetachedHead verifies status does not crash on a detached HEAD and
// reports the detached state.
func TestStatusDetachedHead(t *testing.T) {
	wd := initRepo(t)
	id := commitFile(t, wd, "file.txt", "x\n", "first")

	// Detach HEAD by pointing it straight at the commit. There is no porcelain
	// for this yet, so write the HEAD file directly.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.HeadFile(), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := runStatusCmd(t, wd)
	if !strings.Contains(out, "detached") {
		t.Errorf("status = %q, want it to report a detached HEAD", out)
	}
}

// TestStatusUsage verifies the argument shape is enforced.
func TestStatusUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"status", "extra"}); code == 0 {
		t.Fatal("status with extra args should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
