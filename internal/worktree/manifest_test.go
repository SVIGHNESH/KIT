package worktree

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/openencrypt/kit/internal/objects"
)

// TestScanAgreesWithSnapshot is the load-bearing invariant: the read-only Scan
// must report exactly what a commit would capture. It builds one fixture with a
// nested directory, an executable file, an empty directory, a symlink, and an
// unrepresentable filename, then asserts the working-tree Manifest equals the
// Manifest derived from Snapshot's committed tree - and that both walks skip the
// same paths. If this passes, status cannot lie about what a commit would
// record, even if the shared predicates later drift.
func TestScanAgreesWithSnapshot(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "# hello\n", 0o644)
	write(t, root, "src/main.go", "package main\n", 0o644)
	write(t, root, "src/run.sh", "#!/bin/sh\n", 0o755)
	if err := os.MkdirAll(filepath.Join(root, "empty", "alsoempty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README.md", filepath.Join(root, "link.md")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	// Best-effort: a newline-named file exercises the unrepresentable-name skip
	// on both walks. Filesystems that reject it simply drop this leg of the test.
	badName := filepath.Join(root, "bad\nname.txt")
	if err := os.WriteFile(badName, []byte("y\n"), 0o644); err != nil {
		t.Logf("filesystem rejects newline in name (skipping that leg): %v", err)
	}

	store := newStore(t)
	treeID, snapSkipped, err := Snapshot(store, root)
	if err != nil {
		t.Fatal(err)
	}
	if treeID == "" {
		t.Fatal("fixture produced an empty tree; the invariant test needs files")
	}
	fromCommit, err := TreeManifest(store, treeID)
	if err != nil {
		t.Fatal(err)
	}

	fromWorkingTree, scanSkipped, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(fromWorkingTree, fromCommit) {
		t.Errorf("Scan manifest != Snapshot-derived manifest\n scan   = %v\n commit = %v", fromWorkingTree, fromCommit)
	}

	sort.Strings(snapSkipped)
	sort.Strings(scanSkipped)
	if !reflect.DeepEqual(scanSkipped, snapSkipped) {
		t.Errorf("skipped lists disagree\n scan     = %v\n snapshot = %v", scanSkipped, snapSkipped)
	}
	// Sanity: the symlink must actually have been skipped, not silently included.
	if !contains(scanSkipped, "link.md") {
		t.Errorf("scan skipped = %v, want it to include the symlink link.md", scanSkipped)
	}
}

// TestScanUsesForwardSlashKeys verifies Manifest keys are canonical forward-slash
// paths (so they match the keys TreeManifest builds by joining tree entry names).
func TestScanUsesForwardSlashKeys(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a/b/c.txt", "x\n", 0o644)

	m, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["a/b/c.txt"]; !ok {
		t.Errorf("manifest keys = %v, want the forward-slash key a/b/c.txt", keys(m))
	}
}

// TestScanReadsExecBit verifies the executable mode reaches the Manifest, so a
// mode-only change is visible to status.
func TestScanReadsExecBit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "run.sh", "#!/bin/sh\n", 0o755)
	if info, err := os.Stat(filepath.Join(root, "run.sh")); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm()&0o111 == 0 {
		t.Skip("filesystem does not preserve the execute bit")
	}

	m, _, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := m["run.sh"].Mode; got != objects.ModeExec {
		t.Errorf("run.sh mode = %s, want %s", got, objects.ModeExec)
	}
}

// TestScanEmptyWorkingTree verifies Scan returns an empty (non-nil) Manifest for
// a tree with no representable files, so status can print the clean message.
func TestScanEmptyWorkingTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	m, skipped, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("Scan returned a nil manifest; want an empty non-nil map")
	}
	if len(m) != 0 || len(skipped) != 0 {
		t.Errorf("Scan of an empty tree = %v, skipped %v; want both empty", m, skipped)
	}
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func keys(m Manifest) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
