package worktree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
)

// Checkout makes the working tree rooted at root match the target manifest,
// starting from the current on-disk state described by from. It writes or
// overwrites every file whose content or mode differs from what is on disk,
// deletes every file present in from but absent from target, and prunes any
// directory left empty by a deletion. Parent directories are created as needed.
//
// from should be the manifest of what is currently on disk (from Scan), so
// Checkout knows exactly which files to remove; target is the manifest of the
// commit being switched to (from TreeManifest). Blob content is read from store.
//
// Deletions run before writes so a path that changes between a file and a
// directory across the two manifests (e.g. "a" was a file and now "a/b" is one,
// or the reverse) resolves cleanly in either direction: the stale file or its
// now-empty directory is gone before the new one is written.
//
// Files the working tree could not represent (symlinks, special files) are not
// keyed in either manifest, so Checkout never touches them - they are left in
// place, consistent with kit skipping them everywhere else.
func Checkout(store *objects.Store, root string, from, to Manifest) error {
	// Delete files that are gone in the target, pruning directories the deletion
	// leaves empty. The working tree is never touched outside these known files.
	for path := range from {
		if _, ok := to[path]; ok {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		pruneEmptyDirs(root, filepath.Dir(full))
	}

	// Write or update every file whose content or mode differs from what is on
	// disk. A file already identical (same id and mode) is left as it is.
	for path, entry := range to {
		if cur, ok := from[path]; ok && cur == entry {
			continue
		}
		if err := writeFile(store, root, path, entry); err != nil {
			return err
		}
	}
	return nil
}

// writeFile materializes one blob entry at root/path, creating parent
// directories and setting the file's mode.
func writeFile(store *objects.Store, root, path string, entry Entry) error {
	kind, content, err := store.Read(entry.ID)
	if err != nil {
		return err
	}
	if kind != objects.KindBlob {
		return fmt.Errorf("object %s is a %s, not a blob", entry.ID, kind)
	}

	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	perm := permFor(entry.Mode)
	if err := os.WriteFile(full, content, perm); err != nil {
		return err
	}
	// os.WriteFile applies perm only when creating the file, so a file that
	// already existed keeps its old mode; set it explicitly so a 644<->755 flip
	// carrying identical content still takes effect.
	return os.Chmod(full, perm)
}

// permFor maps a tree mode to the filesystem permission bits Checkout writes.
func permFor(mode string) os.FileMode {
	if mode == objects.ModeExec {
		return 0o755
	}
	return 0o644
}

// pruneEmptyDirs removes dir and its ancestors while they are empty, stopping at
// (and never removing or ascending above) root. The HasPrefix guard is the
// safety boundary: only a directory strictly inside root is ever removed, so the
// walk can never delete the repository root or anything outside it. A non-empty
// directory makes os.Remove fail, which ends the walk.
func pruneEmptyDirs(root, dir string) {
	for strings.HasPrefix(dir, root+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return // not empty (or already gone): nothing more to prune
		}
		dir = filepath.Dir(dir)
	}
}
