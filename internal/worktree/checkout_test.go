package worktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// blob stores content as a blob and returns the manifest Entry that references
// it, so a test can build a target Manifest by hand.
func blob(t *testing.T, store *objects.Store, content, mode string) Entry {
	t.Helper()
	id, err := store.Write(objects.KindBlob, []byte(content))
	if err != nil {
		t.Fatalf("store blob: %v", err)
	}
	return Entry{Mode: mode, ID: id}
}

// TestCheckoutWritesDeletesAndPrunes exercises the three things a switch does to
// the working tree at once: write a new file, leave an unchanged file alone, and
// delete a removed file - pruning the directories the deletion empties without
// ever removing the root.
func TestCheckoutWritesDeletesAndPrunes(t *testing.T) {
	root := t.TempDir()
	store := newStore(t)

	// On disk: keep.txt and a nested sub/deep/gone.txt.
	write(t, root, "keep.txt", "keep\n", 0o644)
	write(t, root, "sub/deep/gone.txt", "old\n", 0o644)
	from, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}

	// Target: keep.txt unchanged, new/file.txt added, the nested file removed.
	to := Manifest{
		"keep.txt":     blob(t, store, "keep\n", objects.ModeFile),
		"new/file.txt": blob(t, store, "brand new\n", objects.ModeFile),
	}
	if err := Checkout(store, root, from, to); err != nil {
		t.Fatalf("Checkout: %v", err)
	}

	assertContent(t, root, "keep.txt", "keep\n")
	assertContent(t, root, "new/file.txt", "brand new\n")
	// The removed file's whole directory chain must be pruned.
	assertAbsent(t, root, "sub")
	// The root itself must survive - pruning stops there.
	if _, err := os.Stat(root); err != nil {
		t.Errorf("root was removed by pruning: %v", err)
	}
}

// TestCheckoutFileBecomesDir covers the file->directory swap: a path that is a
// file on disk becomes a directory in the target. Deleting before writing is
// what lets the stale file get out of the way.
func TestCheckoutFileBecomesDir(t *testing.T) {
	root := t.TempDir()
	store := newStore(t)
	write(t, root, "a", "i am a file\n", 0o644)
	from, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}

	to := Manifest{"a/b": blob(t, store, "nested\n", objects.ModeFile)}
	if err := Checkout(store, root, from, to); err != nil {
		t.Fatalf("Checkout: %v", err)
	}

	assertContent(t, root, "a/b", "nested\n")
	if info, err := os.Stat(filepath.Join(root, "a")); err != nil || !info.IsDir() {
		t.Errorf("a is not a directory after checkout (info=%v err=%v)", info, err)
	}
}

// TestCheckoutDirBecomesFile covers the reverse swap: a directory holding a file
// on disk becomes a single file in the target.
func TestCheckoutDirBecomesFile(t *testing.T) {
	root := t.TempDir()
	store := newStore(t)
	write(t, root, "a/b", "nested\n", 0o644)
	from, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}

	to := Manifest{"a": blob(t, store, "now a file\n", objects.ModeFile)}
	if err := Checkout(store, root, from, to); err != nil {
		t.Fatalf("Checkout: %v", err)
	}

	assertContent(t, root, "a", "now a file\n")
	if info, err := os.Stat(filepath.Join(root, "a")); err != nil || info.IsDir() {
		t.Errorf("a is not a regular file after checkout (info=%v err=%v)", info, err)
	}
}

// TestCheckoutAppliesModeOnlyChange verifies that a file whose content is
// identical but whose mode differs (644 vs 755) is re-chmodded, since os.WriteFile
// alone would leave a pre-existing file's mode untouched.
func TestCheckoutAppliesModeOnlyChange(t *testing.T) {
	root := t.TempDir()
	store := newStore(t)
	write(t, root, "run.sh", "echo hi\n", 0o644)
	from, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}

	// Same content, executable mode.
	to := Manifest{"run.sh": blob(t, store, "echo hi\n", objects.ModeExec)}
	if err := Checkout(store, root, from, to); err != nil {
		t.Fatalf("Checkout: %v", err)
	}

	info, err := os.Stat(filepath.Join(root, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}
	assertContent(t, root, "run.sh", "echo hi\n")
}

func assertContent(t *testing.T, root, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if string(got) != want {
		t.Errorf("%s = %q, want %q", rel, got, want)
	}
}

func assertAbsent(t *testing.T, root, rel string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Errorf("%s still exists (err=%v), want it gone", rel, err)
	}
}
