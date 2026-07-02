package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
