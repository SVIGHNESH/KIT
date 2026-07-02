package cli

import (
	"strconv"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

// markedSeq returns the sequence number of the entry kit journal flags as the
// next undo target, failing the test if no entry is marked.
func markedSeq(t *testing.T, output string) int {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "kit undo will reverse this") {
			continue
		}
		hash := strings.IndexByte(line, '#')
		if hash < 0 {
			t.Fatalf("marked line has no seq: %q", line)
		}
		rest := line[hash+1:]
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		n, err := strconv.Atoi(rest[:end])
		if err != nil {
			t.Fatalf("parse seq from %q: %v", line, err)
		}
		return n
	}
	t.Fatalf("no next-undo marker in output:\n%s", output)
	return 0
}

// TestJournalEmpty verifies a repository with no recorded operations reports so
// plainly rather than printing an empty list or erroring.
func TestJournalEmpty(t *testing.T) {
	wd := initRepo(t)

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "No operations recorded yet") {
		t.Errorf("journal output = %q, want the empty-journal message", out.String())
	}
}

// TestJournalListsNewestFirst verifies both commits appear, newest first, with
// the newest marked as the next undo target.
func TestJournalListsNewestFirst(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()

	first := strings.Index(got, `"first"`)
	second := strings.Index(got, `"second"`)
	if first < 0 || second < 0 {
		t.Fatalf("journal output missing a commit summary:\n%s", got)
	}
	if second > first {
		t.Errorf("journal is not newest-first: 'second' should precede 'first':\n%s", got)
	}

	// The newest commit (#2) is the one a fresh undo reverses.
	if seq := markedSeq(t, got); seq != 2 {
		t.Errorf("marked next-undo seq = %d, want 2 (the newest commit)", seq)
	}
}

// TestJournalMarksUndoneAndNextTarget verifies that after an undo the reversed
// commit is labelled (undone), the undo itself is listed, and the next-undo
// marker walks back to the previous commit.
func TestJournalMarksUndoneAndNextTarget(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()

	// The undone commit must carry the (undone) label on its own line.
	labelledUndone := false
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, `"second"`) && strings.Contains(line, "commit") && !strings.HasPrefix(strings.TrimSpace(line), "#3") {
			if strings.Contains(line, "(undone)") {
				labelledUndone = true
			}
		}
	}
	if !labelledUndone {
		t.Errorf("the undone commit is not labelled (undone):\n%s", got)
	}

	// The undo operation itself is shown (honest, unlike a hidden reflog rewind).
	if !strings.Contains(got, "undo commit") {
		t.Errorf("journal does not show the undo operation:\n%s", got)
	}

	// After undoing #2, the next undo walks back to the first commit (#1).
	if seq := markedSeq(t, got); seq != 1 {
		t.Errorf("marked next-undo seq = %d, want 1 (undo walks back)", seq)
	}
}

// TestJournalMarkerMatchesUndoTarget is the load-bearing consistency test: the
// entry kit journal flags as next-undo must equal journal.Target (the exact
// function kit undo consults) and must be the entry undo actually reverses, so
// the display can never point at a different operation than undo performs.
func TestJournalMarkerMatchesUndoTarget(t *testing.T) {
	wd := initRepo(t)
	first := commitFile(t, wd, "file.txt", "one\n", "first")
	commitFile(t, wd, "file.txt", "two\n", "second")

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	marked := markedSeq(t, out.String())

	l, err := repo.Discover(wd)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		t.Fatal(err)
	}
	target, ok := journal.Target(entries)
	if !ok {
		t.Fatal("expected a target")
	}
	if marked != target.Seq {
		t.Fatalf("journal marked seq %d, but journal.Target = %d", marked, target.Seq)
	}

	// And undo must actually reverse that entry, returning the ref to first.
	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}
	got, err := repo.ReadRef(l, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Errorf("after undo, ref = %s, want first commit %s (the entry journal marked)", got, first)
	}
}

// TestJournalShowsBranchDelete verifies a journaled branch deletion appears in
// the log and, being the newest undoable operation, is the marked next-undo.
func TestJournalShowsBranchDelete(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	env, _, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"branch", "feature"}); code != 0 {
		t.Fatalf("branch create exit = %d, stderr = %q", code, errBuf.String())
	}
	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"branch", "-d", "feature"}); code != 0 {
		t.Fatalf("branch -d exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()
	if !strings.Contains(got, "delete branch feature") {
		t.Errorf("journal does not show the branch deletion:\n%s", got)
	}
	// Branch creation is not journaled, so the deletion is the newest op and the
	// marked next-undo (kit undo would restore the deleted branch).
	markedLine := ""
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "kit undo will reverse this") {
			markedLine = line
		}
	}
	if !strings.Contains(markedLine, "delete branch feature") {
		t.Errorf("next-undo marker is not on the branch deletion; marked = %q", markedLine)
	}
}

// TestJournalReflectsRedo pins the intended display after commit -> undo -> redo:
// the redo operation is shown, the re-applied commit is no longer labelled
// (undone), and the next-undo marker lands back on that commit (undoing again
// re-undoes it). Marking the older commit rather than the recent redo entry is
// honest - undo re-targets the live forward op - and is asserted here so it never
// reads as a bug.
func TestJournalReflectsRedo(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "first")

	run(t, wd, "undo")
	run(t, wd, "redo")

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()

	// The redo operation is shown honestly, like the undo before it.
	if !strings.Contains(got, "redo commit") {
		t.Errorf("journal does not show the redo operation:\n%s", got)
	}
	// The re-applied commit must NOT be labelled undone: it is live again.
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, `"first"`) && strings.Contains(line, "commit") &&
			!strings.Contains(line, "undo") && !strings.Contains(line, "redo") &&
			strings.Contains(line, "(undone)") {
			t.Errorf("re-applied commit is still labelled (undone) after redo:\n%s", got)
		}
	}
	// Undoing again re-undoes the commit, so it carries the next-undo marker.
	if seq := markedSeq(t, got); seq != 1 {
		t.Errorf("marked next-undo seq = %d, want 1 (the re-applied commit)", seq)
	}
}

// TestJournalNoTargetWhenAllUndone verifies that when every operation has been
// undone, entries are still listed but no line claims to be the next undo -
// exercising the hasTarget == false branch, and matching that a fresh kit undo
// would report "nothing to undo".
func TestJournalNoTargetWhenAllUndone(t *testing.T) {
	wd := initRepo(t)
	commitFile(t, wd, "file.txt", "one\n", "only")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"undo"}); code != 0 {
		t.Fatalf("undo exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal"}); code != 0 {
		t.Fatalf("journal exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()
	if !strings.Contains(got, `"only"`) {
		t.Errorf("journal should still list the undone commit:\n%s", got)
	}
	if strings.Contains(got, "kit undo will reverse this") {
		t.Errorf("journal marked a next-undo target when everything is undone:\n%s", got)
	}
	if !strings.Contains(got, "(undone)") {
		t.Errorf("the sole commit should be labelled (undone):\n%s", got)
	}
}

// TestJournalRejectsArgs verifies the read-only command takes no arguments.
func TestJournalRejectsArgs(t *testing.T) {
	wd := initRepo(t)

	env, _, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"journal", "extra"}); code != 1 {
		t.Fatalf("journal with args exit = %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "usage:") {
		t.Errorf("stderr = %q, want a usage message", errBuf.String())
	}
}

// TestJournalRequiresRepo verifies the command fails cleanly outside a repo.
func TestJournalRequiresRepo(t *testing.T) {
	env, _, errBuf := newEnv(t.TempDir())
	if code := Dispatch(env, []string{"journal"}); code == 0 {
		t.Fatal("journal outside a repo should fail")
	}
	if !strings.Contains(errBuf.String(), "not a kit repository") {
		t.Errorf("stderr = %q", errBuf.String())
	}
}
