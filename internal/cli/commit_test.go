package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
)

// commitEnv returns an Env with captured I/O, a fixed clock, and a fixed author
// identity, so a commit's id is fully reproducible.
func commitEnv(wd string) (*Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	fixed := time.Unix(1700000000, 0).UTC()
	vars := map[string]string{
		"KIT_AUTHOR_NAME":  "Test User",
		"KIT_AUTHOR_EMAIL": "test@kit.example",
	}
	env := &Env{
		Stdout: &out,
		Stderr: &errBuf,
		Wd:     wd,
		Now:    func() time.Time { return fixed },
		Getenv: func(k string) string { return vars[k] },
	}
	return env, &out, &errBuf
}

// initRepo initializes a repository in a fresh temp dir and returns its path.
func initRepo(t *testing.T) string {
	t.Helper()
	wd := t.TempDir()
	env, _, _ := newEnv(wd)
	if code := Dispatch(env, []string{"init"}); code != 0 {
		t.Fatalf("init exit = %d", code)
	}
	return wd
}

// TestCommitPinnedID locks the porcelain end to end: a known tree, no parent,
// a fixed identity, and a fixed clock must always produce the same commit id.
// This proves both the on-disk commit format and that clock/identity injection
// actually reaches the signature.
func TestCommitPinnedID(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "hello kit\n")

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "first"}); code != 0 {
		t.Fatalf("commit exit = %d, stderr = %q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "(root-commit)") {
		t.Errorf("initial commit output = %q, want (root-commit)", out.String())
	}

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}

	const want = "863c6c5d703f842d460fc9aa2d86e8c8c912f24077debf114e1fb46282a15a7c"
	if id != want {
		t.Errorf("commit id = %s, want %s", id, want)
	}
}

// TestCommitParentChain verifies that a second commit records the first as its
// parent and that the branch ref advances to the latest commit.
func TestCommitParentChain(t *testing.T) {
	wd := initRepo(t)
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, wd, "file.txt", "one\n")
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "first"}); code != 0 {
		t.Fatalf("first commit exit = %d, stderr = %q", code, errBuf.String())
	}
	first, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, wd, "file.txt", "two\n")
	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "second"}); code != 0 {
		t.Fatalf("second commit exit = %d, stderr = %q", code, errBuf.String())
	}
	second, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}

	if second == first {
		t.Fatal("branch ref did not advance to the second commit")
	}

	store := objects.NewStore(l.ObjectsDir())
	_, content, err := store.Read(second)
	if err != nil {
		t.Fatal(err)
	}
	c, err := objects.DecodeCommit(content)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Parents) != 1 || c.Parents[0] != first {
		t.Errorf("second commit parents = %v, want [%s]", c.Parents, first)
	}
}

// TestCommitRejectsUnchanged verifies that committing with no changes since the
// last commit fails instead of recording an empty commit.
func TestCommitRejectsUnchanged(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "same\n")

	env, _, _ := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "first"}); code != 0 {
		t.Fatalf("first commit exit = %d", code)
	}

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "again"}); code == 0 {
		t.Fatal("committing with no changes should fail")
	}
	if !strings.Contains(errBuf.String(), "nothing to commit") {
		t.Errorf("stderr = %q, want 'nothing to commit'", errBuf.String())
	}
}

// TestCommitRequiresIdentity verifies that a missing author identity is a clear,
// actionable error rather than an anonymous or crashing commit.
func TestCommitRequiresIdentity(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "data\n")

	var out, errBuf bytes.Buffer
	env := &Env{
		Stdout: &out,
		Stderr: &errBuf,
		Wd:     wd,
		Now:    func() time.Time { return time.Unix(1700000000, 0).UTC() },
		Getenv: func(string) string { return "" },
	}
	if code := Dispatch(env, []string{"commit", "-m", "x"}); code == 0 {
		t.Fatal("commit without identity should fail")
	}
	if !strings.Contains(errBuf.String(), "KIT_AUTHOR_NAME") {
		t.Errorf("stderr = %q, want mention of KIT_AUTHOR_NAME", errBuf.String())
	}
}

// TestCommitEmptyTree verifies that committing an empty working tree is a clean
// error, not a crash.
func TestCommitEmptyTree(t *testing.T) {
	wd := initRepo(t)

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "nothing"}); code == 0 {
		t.Fatal("committing an empty working tree should fail")
	}
	if !strings.Contains(errBuf.String(), "nothing to commit") {
		t.Errorf("stderr = %q, want 'nothing to commit'", errBuf.String())
	}
}

// TestCommitUsage verifies the argument shape is enforced.
func TestCommitUsage(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "data\n")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "wrong"}); code == 0 {
		t.Fatal("commit without -m should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
