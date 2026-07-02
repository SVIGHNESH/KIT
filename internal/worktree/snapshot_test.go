package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// newStore returns a store backed by a fresh temp directory.
func newStore(t *testing.T) *objects.Store {
	t.Helper()
	return objects.NewStore(filepath.Join(t.TempDir(), "objects"))
}

// write creates a file (relative to dir) with the given content and mode,
// creating parent directories as needed.
func write(t *testing.T, dir, name, content string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		t.Fatal(err)
	}
}

// findEntry returns the tree entry with the given name, or fails.
func findEntry(t *testing.T, entries []objects.TreeEntry, name string) objects.TreeEntry {
	t.Helper()
	for _, e := range entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no tree entry named %q in %v", name, entries)
	return objects.TreeEntry{}
}

// readTree reads and decodes the tree object with the given id.
func readTree(t *testing.T, store *objects.Store, id string) []objects.TreeEntry {
	t.Helper()
	kind, content, err := store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if kind != objects.KindTree {
		t.Fatalf("object %s is %q, want tree", id, kind)
	}
	entries, err := objects.DecodeTree(content)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// TestSnapshotPinnedID locks the on-disk format: a known set of files must
// always produce the same root tree id. All files use mode 0o644 so the id is
// independent of the host umask.
func TestSnapshotPinnedID(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "# hello\n", 0o644)
	write(t, root, "src/main.go", "package main\n", 0o644)
	write(t, root, "src/util.go", "package main\n", 0o644)

	store := newStore(t)
	id, skipped, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped = %v, want none", skipped)
	}

	const want = "76c7f1513ad77ce5a3eacb674b1a64ab017eeccd32517222240aedeb74910bba"
	if id != want {
		t.Errorf("root tree id = %s, want %s", id, want)
	}
}

// TestSnapshotBuildsNestedTrees verifies the walk stores blobs and subtrees and
// wires them together with the right modes and kinds.
func TestSnapshotBuildsNestedTrees(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "# hello\n", 0o644)
	write(t, root, "src/main.go", "package main\n", 0o644)

	store := newStore(t)
	id, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}

	rootEntries := readTree(t, store, id)
	if len(rootEntries) != 2 {
		t.Fatalf("root tree has %d entries, want 2", len(rootEntries))
	}

	readme := findEntry(t, rootEntries, "README.md")
	if readme.Mode != objects.ModeFile || readme.Kind != objects.KindBlob {
		t.Errorf("README.md entry = %+v", readme)
	}

	src := findEntry(t, rootEntries, "src")
	if src.Mode != objects.ModeDir || src.Kind != objects.KindTree {
		t.Errorf("src entry = %+v", src)
	}
	srcEntries := readTree(t, store, src.ID)
	main := findEntry(t, srcEntries, "main.go")
	if main.Kind != objects.KindBlob {
		t.Errorf("src/main.go entry = %+v", main)
	}
}

// TestSnapshotExecutableBit checks that the execute bit round-trips into the
// tree mode. It first confirms the temp filesystem preserves the mode so a
// failure points at kit, not at the environment.
func TestSnapshotExecutableBit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "run.sh", "#!/bin/sh\n", 0o755)
	write(t, root, "data.txt", "plain\n", 0o644)

	if info, err := os.Stat(filepath.Join(root, "run.sh")); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}

	store := newStore(t)
	id, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	entries := readTree(t, store, id)

	if got := findEntry(t, entries, "run.sh").Mode; got != objects.ModeExec {
		t.Errorf("run.sh mode = %s, want %s", got, objects.ModeExec)
	}
	if got := findEntry(t, entries, "data.txt").Mode; got != objects.ModeFile {
		t.Errorf("data.txt mode = %s, want %s", got, objects.ModeFile)
	}
}

// TestSnapshotSkipsEmptyDirs verifies that a directory containing only other
// empty directories produces no tree entry at all.
func TestSnapshotSkipsEmptyDirs(t *testing.T) {
	root := t.TempDir()
	write(t, root, "keep.txt", "x\n", 0o644)
	if err := os.MkdirAll(filepath.Join(root, "empty", "alsoempty"), 0o755); err != nil {
		t.Fatal(err)
	}

	store := newStore(t)
	id, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	entries := readTree(t, store, id)
	if len(entries) != 1 || entries[0].Name != "keep.txt" {
		t.Errorf("entries = %v, want only keep.txt", entries)
	}
}

// TestSnapshotEmptyTree verifies that a working tree with no representable
// files yields the empty id rather than crashing.
func TestSnapshotEmptyTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".kit", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}

	store := newStore(t)
	id, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		t.Errorf("id = %q, want empty", id)
	}
}

// TestSnapshotExcludesKitDir verifies that the .kit metadata directory is never
// part of a snapshot.
func TestSnapshotExcludesKitDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, "file.txt", "x\n", 0o644)
	write(t, root, ".kit/HEAD", "ref: refs/heads/main\n", 0o644)

	store := newStore(t)
	id, _, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range readTree(t, store, id) {
		if e.Name == ".kit" {
			t.Fatal(".kit was snapshotted")
		}
	}
}

// TestSnapshotSkipsUnrepresentableName verifies that a file whose name contains
// a newline (legal on Linux, but not expressible in a tree line) is reported as
// skipped rather than aborting the whole snapshot.
func TestSnapshotSkipsUnrepresentableName(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ok.txt", "x\n", 0o644)
	bad := filepath.Join(root, "bad\nname.txt")
	if err := os.WriteFile(bad, []byte("y\n"), 0o644); err != nil {
		t.Skipf("filesystem rejects newline in name: %v", err)
	}

	store := newStore(t)
	id, skipped, err := Snapshot(store, root)
	if err != nil {
		t.Fatalf("snapshot aborted on an odd filename: %v", err)
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "name.txt") {
		t.Errorf("skipped = %v, want the newline-named file", skipped)
	}
	entries := readTree(t, store, id)
	if len(entries) != 1 || entries[0].Name != "ok.txt" {
		t.Errorf("entries = %v, want only ok.txt", entries)
	}
}

// TestSnapshotReportsSkipped verifies that a symlink is reported as skipped
// rather than silently dropped or dereferenced.
func TestSnapshotReportsSkipped(t *testing.T) {
	root := t.TempDir()
	write(t, root, "real.txt", "x\n", 0o644)
	if err := os.Symlink("real.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	store := newStore(t)
	id, skipped, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 1 || skipped[0] != "link.txt" {
		t.Errorf("skipped = %v, want [link.txt]", skipped)
	}
	for _, e := range readTree(t, store, id) {
		if e.Name == "link.txt" {
			t.Fatal("symlink was snapshotted")
		}
	}
}
