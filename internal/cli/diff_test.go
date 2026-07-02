package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/worktree"
)

// runDiffCmd runs `kit diff` and returns its stdout, failing on a non-zero exit.
func runDiffCmd(t *testing.T, wd string) string {
	t.Helper()
	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"diff"}); code != 0 {
		t.Fatalf("diff exit = %d, stderr = %q", code, errBuf.String())
	}
	return out.String()
}

// TestDiffModifiedFile is the core case: a changed line must appear as a removed
// line and an added line inside a correctly-numbered hunk.
func TestDiffModifiedFile(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "line1\nline2\nline3\n", "first")
	writeFile(t, wd, "file.txt", "line1\nCHANGED\nline3\n")

	out := runDiffCmd(t, wd)
	for _, want := range []string{
		"diff --kit a/file.txt b/file.txt",
		"--- a/file.txt",
		"+++ b/file.txt",
		"@@ -1,3 +1,3 @@",
		"-line2",
		"+CHANGED",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diff = %q, want it to contain %q", out, want)
		}
	}
	// The unchanged lines must be shown as context (space prefix), not dropped.
	if !strings.Contains(out, " line1") || !strings.Contains(out, " line3") {
		t.Errorf("diff = %q, want line1 and line3 as context", out)
	}
}

// TestDiffAddedFile verifies a file created after the last commit is shown as a
// pure insertion against /dev/null.
func TestDiffAddedFile(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "keep.txt", "kept\n", "first")
	writeFile(t, wd, "extra.txt", "brand new\n")

	out := runDiffCmd(t, wd)
	for _, want := range []string{
		"diff --kit a/extra.txt b/extra.txt",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/extra.txt",
		"@@ -0,0 +1 @@",
		"+brand new",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diff = %q, want it to contain %q", out, want)
		}
	}
}

// TestDiffDeletedFile verifies a removed file is shown as a pure deletion against
// /dev/null.
func TestDiffDeletedFile(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "keep.txt", "kept\n", "first")
	commitFile(t, wd, "gone.txt", "goodbye\n", "second")
	if err := os.Remove(filepath.Join(wd, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	out := runDiffCmd(t, wd)
	for _, want := range []string{
		"diff --kit a/gone.txt b/gone.txt",
		"deleted file mode 100644",
		"--- a/gone.txt",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-goodbye",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diff = %q, want it to contain %q", out, want)
		}
	}
}

// TestDiffModeOnlyChange verifies that flipping the execute bit with identical
// content reports the mode change and no content hunk - there is nothing in the
// bytes to diff.
func TestDiffModeOnlyChange(t *testing.T) {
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

	out := runDiffCmd(t, wd)
	for _, want := range []string{"old mode 100644", "new mode 100755"} {
		if !strings.Contains(out, want) {
			t.Errorf("diff = %q, want it to contain %q", out, want)
		}
	}
	if strings.Contains(out, "@@") {
		t.Errorf("diff = %q, want no content hunk for a mode-only change", out)
	}
}

// TestDiffNoChanges verifies a clean working tree reports nothing to diff rather
// than emitting an empty header.
func TestDiffNoChanges(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "stable\n", "first")

	out := runDiffCmd(t, wd)
	if !strings.Contains(out, "No changes since the last commit.") {
		t.Errorf("diff = %q, want the no-changes message", out)
	}
	if strings.Contains(out, "diff --kit") {
		t.Errorf("diff = %q, want no file diffs when clean", out)
	}
}

// TestDiffBinaryFile verifies a NUL-containing file is reported as binary rather
// than dumping unreadable bytes as a line diff.
func TestDiffBinaryFile(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "blob.bin", "\x00before\x00", "first")
	writeFile(t, wd, "blob.bin", "\x00after\x00")

	out := runDiffCmd(t, wd)
	if !strings.Contains(out, "Binary files a/blob.bin and b/blob.bin differ") {
		t.Errorf("diff = %q, want a binary-files line", out)
	}
	if strings.Contains(out, "@@") {
		t.Errorf("diff = %q, want no hunk for a binary file", out)
	}
}

// TestDiffNoFinalNewline verifies that removing a file's trailing newline is a
// real, visible change (consistent with status, which sees a different blob id),
// flagged with the conventional marker.
func TestDiffNoFinalNewline(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "a\nb\n", "first")
	writeFile(t, wd, "file.txt", "a\nb")

	out := runDiffCmd(t, wd)
	if !strings.Contains(out, `\ No newline at end of file`) {
		t.Errorf("diff = %q, want the no-newline marker", out)
	}
	if !strings.Contains(out, "-b") || !strings.Contains(out, "+b") {
		t.Errorf("diff = %q, want the last line shown as changed", out)
	}
}

// TestDiffUnbornBranch verifies that with no commits yet, every file diffs as
// newly added (the committed manifest is empty).
func TestDiffUnbornBranch(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "hello\n")

	out := runDiffCmd(t, wd)
	if !strings.Contains(out, "new file mode 100644") || !strings.Contains(out, "+hello") {
		t.Errorf("diff = %q, want file.txt shown as added on an unborn branch", out)
	}
}

// TestDiffMatchesStatusChangeSet is the load-bearing invariant: the set of paths
// diff emits a section for must equal the set kit status reports as changed. The
// two commands share diffManifests, but this asserts the shared result is never
// filtered differently on the way to output (e.g. a binary or mode-only change
// silently dropped by one and not the other).
func TestDiffMatchesStatusChangeSet(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "keep.txt", "v1\n", "first")
	commitFile(t, wd, "gone.txt", "v1\n", "second")
	commitFile(t, wd, "run.sh", "#!/bin/sh\n", "third")
	commitFile(t, wd, "blob.bin", "\x00v1\x00", "fourth")

	// Mutate the tree so every change kind is present at once.
	writeFile(t, wd, "keep.txt", "v2\n")       // modified (content)
	writeFile(t, wd, "extra.txt", "new\n")     // added
	writeFile(t, wd, "blob.bin", "\x00v2\x00") // modified (binary)
	if err := os.Remove(filepath.Join(wd, "gone.txt")); err != nil {
		t.Fatal(err)
	} // deleted
	runPath := filepath.Join(wd, "run.sh")
	if err := os.Chmod(runPath, 0o755); err != nil {
		t.Fatal(err)
	} // modified (mode-only)
	// The mode-only change is one of the five expected paths; if the filesystem
	// silently drops the execute bit, run.sh is not modified and the fixture no
	// longer exercises every change kind, so skip rather than fail spuriously.
	if info, err := os.Stat(runPath); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}

	// The set status/diff both derive their work from.
	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	store := objects.NewStore(l.ObjectsDir())
	committed, _, err := committedManifest(l, store)
	if err != nil {
		t.Fatal(err)
	}
	working, _, err := worktree.Scan(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	var wantPaths []string
	for _, c := range diffManifests(committed, working) {
		wantPaths = append(wantPaths, c.path)
	}
	sort.Strings(wantPaths)

	// The set diff actually emitted a section header for.
	var gotPaths []string
	const marker = "diff --kit a/"
	for _, line := range strings.Split(runDiffCmd(t, wd), "\n") {
		if rest, ok := strings.CutPrefix(line, marker); ok {
			gotPaths = append(gotPaths, strings.SplitN(rest, " ", 2)[0])
		}
	}
	sort.Strings(gotPaths)

	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Errorf("diff emitted sections for %v, but status change set is %v", gotPaths, wantPaths)
	}
	// Sanity: the fixture must actually exercise all four kinds.
	if len(wantPaths) != 5 {
		t.Fatalf("fixture produced %d changes, want 5 (keep, extra, blob, gone, run.sh)", len(wantPaths))
	}
}

// TestDiffUsage verifies the argument shape is enforced.
func TestDiffUsage(t *testing.T) {
	wd := initRepo(t)
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"diff", "extra"}); code == 0 {
		t.Fatal("diff with extra args should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
