// Package worktree turns a working directory on disk into kit objects.
//
// Snapshot is the heart of kit's index-free model: instead of a staging area
// that must be kept in sync with reality, a commit is simply a snapshot of the
// working tree exactly as it is at the moment you run the command. The walk
// writes a blob for every file and a tree for every directory, bottom-up, and
// returns the id of the root tree.
package worktree

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
)

// Snapshot walks the working tree rooted at root, stores a blob for every file
// and a tree for every non-empty directory, and returns the id of the root
// tree. The repository metadata directory (.kit) is never included.
//
// skipped lists paths (relative to root) that could not be represented as a
// blob or tree - symlinks, sockets, devices, and other non-regular files. They
// are reported rather than silently dropped so the caller can warn, keeping a
// commit honest about what it did and did not capture.
//
// A directory that contains no representable files (directly or transitively)
// produces no tree at all, matching the familiar rule that empty directories
// are not tracked. If the whole working tree is empty in that sense, treeID is
// the empty string.
func Snapshot(store *objects.Store, root string) (treeID string, skipped []string, err error) {
	id, err := snapshotDir(store, root, root, &skipped)
	return id, skipped, err
}

// snapshotDir snapshots a single directory and returns the id of the tree it
// produced, or "" if the directory held nothing worth recording.
func snapshotDir(store *objects.Store, root, dir string, skipped *[]string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}

	var treeEntries []objects.TreeEntry
	for _, entry := range entries {
		name := entry.Name()
		if name == repo.MetaDir {
			continue // never snapshot the repository's own metadata
		}
		full := filepath.Join(dir, name)

		// A name a tree entry cannot hold (it contains a newline, which would
		// break the line framing) is reported as skipped rather than aborting
		// the whole snapshot. This mirrors exactly what EncodeTree rejects, so
		// the walk never hands the codec a name it will refuse.
		if strings.ContainsAny(name, "\n/") {
			*skipped = append(*skipped, relOrFull(root, full))
			continue
		}

		// DirEntry.Type reports the entry's own type without following a
		// symlink, so a symlinked directory is classified as a link (and
		// skipped) rather than silently recursed into or escaped through.
		switch typ := entry.Type(); {
		case typ.IsDir():
			id, err := snapshotDir(store, root, full, skipped)
			if err != nil {
				return "", err
			}
			if id == "" {
				continue // empty subtree: not tracked
			}
			treeEntries = append(treeEntries, objects.TreeEntry{
				Mode: objects.ModeDir,
				Kind: objects.KindTree,
				ID:   id,
				Name: name,
			})
		case typ.IsRegular():
			e, err := snapshotFile(store, full, name)
			if err != nil {
				return "", err
			}
			treeEntries = append(treeEntries, e)
		default:
			*skipped = append(*skipped, relOrFull(root, full))
		}
	}

	if len(treeEntries) == 0 {
		return "", nil
	}

	// EncodeTree sorts entries by name, so the append order above does not
	// affect the resulting id.
	encoded, err := objects.EncodeTree(treeEntries)
	if err != nil {
		return "", err
	}
	return store.Write(objects.KindTree, encoded)
}

// relOrFull renders a path relative to root for user-facing reporting, falling
// back to the absolute path if it cannot be made relative.
func relOrFull(root, full string) string {
	if rel, err := filepath.Rel(root, full); err == nil {
		return rel
	}
	return full
}

// snapshotFile stores a regular file as a blob and returns its tree entry,
// choosing an executable mode when any execute bit is set.
func snapshotFile(store *objects.Store, path, name string) (objects.TreeEntry, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return objects.TreeEntry{}, err
	}
	id, err := store.Write(objects.KindBlob, content)
	if err != nil {
		return objects.TreeEntry{}, err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return objects.TreeEntry{}, err
	}
	mode := objects.ModeFile
	if info.Mode().Perm()&0o111 != 0 {
		mode = objects.ModeExec
	}
	return objects.TreeEntry{Mode: mode, Kind: objects.KindBlob, ID: id, Name: name}, nil
}
