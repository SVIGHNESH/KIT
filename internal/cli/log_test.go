package cli

import (
	"strings"
	"testing"
)

// TestLogNewestFirst verifies kit log walks the first-parent chain and prints
// every commit newest first, with the author line for each. The Date line's
// exact text is deliberately not pinned here (day-of-week and offset rendering
// are brittle); time semantics are pinned in the sig round-trip test instead.
func TestLogNewestFirst(t *testing.T) {
	wd := initRepo(t)

	writeFile(t, wd, "file.txt", "one\n")
	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "first"}); code != 0 {
		t.Fatalf("first commit exit = %d, stderr = %q", code, errBuf.String())
	}

	writeFile(t, wd, "file.txt", "two\n")
	env, _, errBuf = commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "second"}); code != 0 {
		t.Fatalf("second commit exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"log"}); code != 0 {
		t.Fatalf("log exit = %d, stderr = %q", code, errBuf.String())
	}
	got := out.String()

	firstIdx := strings.Index(got, "first")
	secondIdx := strings.Index(got, "second")
	if firstIdx < 0 || secondIdx < 0 {
		t.Fatalf("log output missing a commit message:\n%s", got)
	}
	if secondIdx > firstIdx {
		t.Errorf("log is not newest first (second should precede first):\n%s", got)
	}
	if strings.Count(got, "commit ") != 2 {
		t.Errorf("expected 2 commit headers, got:\n%s", got)
	}
	if !strings.Contains(got, "Author: Test User <test@kit.example>") {
		t.Errorf("log missing author line:\n%s", got)
	}
	if !strings.Contains(got, "Date:   ") {
		t.Errorf("log missing date line:\n%s", got)
	}
}

// TestLogUnborn verifies kit log on a repository with no commits is a clean
// error, not a crash or empty success.
func TestLogUnborn(t *testing.T) {
	wd := initRepo(t)

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"log"}); code == 0 {
		t.Fatal("log with no commits should fail")
	}
	if !strings.Contains(errBuf.String(), "no commits yet") {
		t.Errorf("stderr = %q, want 'no commits yet'", errBuf.String())
	}
}

// TestLogMessageIndented verifies the commit message body is indented under the
// header, matching the familiar log layout.
func TestLogMessageIndented(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "one\n")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "a clear message"}); code != 0 {
		t.Fatalf("commit exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"log"}); code != 0 {
		t.Fatalf("log exit = %d, stderr = %q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "\n    a clear message\n") {
		t.Errorf("message not indented in log output:\n%s", out.String())
	}
}

// TestLogMultilineNoTrailingSpace verifies a blank line inside a multi-line
// commit message renders as a truly empty line, not four trailing spaces.
func TestLogMultilineNoTrailingSpace(t *testing.T) {
	wd := initRepo(t)
	writeFile(t, wd, "file.txt", "one\n")

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"commit", "-m", "subject\n\nbody paragraph"}); code != 0 {
		t.Fatalf("commit exit = %d, stderr = %q", code, errBuf.String())
	}

	env, out, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"log"}); code != 0 {
		t.Fatalf("log exit = %d, stderr = %q", code, errBuf.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if line != strings.TrimRight(line, " \t") {
			t.Errorf("log line has trailing whitespace: %q", line)
		}
	}
	if !strings.Contains(out.String(), "    subject\n\n    body paragraph\n") {
		t.Errorf("multi-line message not rendered with an empty separator line:\n%s", out.String())
	}
}

// TestLogRejectsArgs verifies unexpected arguments are rejected rather than
// silently ignored.
func TestLogRejectsArgs(t *testing.T) {
	wd := initRepo(t)

	env, _, errBuf := commitEnv(wd)
	if code := Dispatch(env, []string{"log", "extra"}); code == 0 {
		t.Fatal("log with extra args should fail")
	}
	if !strings.Contains(errBuf.String(), "usage") {
		t.Errorf("stderr = %q, want usage", errBuf.String())
	}
}
