package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newEnv returns an Env whose stdout/stderr are captured in buffers and whose
// working directory is wd.
func newEnv(wd string) (*Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	return &Env{Stdout: &out, Stderr: &errBuf, Wd: wd}, &out, &errBuf
}

// writeFile creates name (relative to dir) with the given content.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInitHashCatRoundTrip(t *testing.T) {
	wd := t.TempDir()

	// init
	env, out, _ := newEnv(wd)
	if code := Dispatch(env, []string{"init"}); code != 0 {
		t.Fatalf("init exit = %d", code)
	}
	if !strings.Contains(out.String(), "Initialized empty kit repository") {
		t.Errorf("init output = %q", out.String())
	}

	// write a working-tree file and hash it
	content := "the quick brown fox\n"
	writeFile(t, wd, "note.txt", content)

	env, out, _ = newEnv(wd)
	if code := Dispatch(env, []string{"hash-object", "note.txt"}); code != 0 {
		t.Fatalf("hash-object exit = %d", code)
	}
	id := strings.TrimSpace(out.String())
	if len(id) != 64 {
		t.Fatalf("id = %q, want 64 hex chars", id)
	}

	// read it back
	env, out, _ = newEnv(wd)
	if code := Dispatch(env, []string{"cat-object", id}); code != 0 {
		t.Fatalf("cat-object exit = %d", code)
	}
	if out.String() != content {
		t.Errorf("cat-object = %q, want %q", out.String(), content)
	}
}

func TestHashObjectRequiresRepo(t *testing.T) {
	wd := t.TempDir()
	writeFile(t, wd, "x.txt", "data")

	env, _, errBuf := newEnv(wd)
	if code := Dispatch(env, []string{"hash-object", "x.txt"}); code == 0 {
		t.Fatal("hash-object outside a repo should fail")
	}
	if !strings.Contains(errBuf.String(), "not a kit repository") {
		t.Errorf("stderr = %q", errBuf.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	env, _, errBuf := newEnv(t.TempDir())
	if code := Dispatch(env, []string{"frobnicate"}); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "unknown command") {
		t.Errorf("stderr = %q", errBuf.String())
	}
}

func TestVersion(t *testing.T) {
	env, out, _ := newEnv(t.TempDir())
	if code := Dispatch(env, []string{"version"}); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), Version) {
		t.Errorf("version output = %q", out.String())
	}
}

func TestHelpListsCommands(t *testing.T) {
	env, out, _ := newEnv(t.TempDir())
	if code := Dispatch(env, nil); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	for _, name := range []string{"init", "status", "commit", "log", "undo", "hash-object", "cat-object"} {
		if !strings.Contains(out.String(), name) {
			t.Errorf("help missing command %q; output = %q", name, out.String())
		}
	}
}
