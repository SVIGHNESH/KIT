// Package worktree turns a working directory on disk into kit objects, and back
// into a comparable view of what a commit would (or did) capture.
//
// Snapshot is the heart of kit's index-free model: instead of a staging area
// that must be kept in sync with reality, a commit is simply a snapshot of the
// working tree exactly as it is at the moment you run the command. The walk
// writes a blob for every file and a tree for every directory, bottom-up, and
// returns the id of the root tree.
//
// Scan is Snapshot's read-only twin: it produces a flat Manifest of the working
// tree (path -> content id) without writing anything, applying the identical
// skip rules so a file Scan reports is exactly a file a commit would record.
// TreeManifest flattens a committed tree into the same Manifest form, so kit
// status and kit diff compare the working tree against history as like-for-like.
package worktree

import (
	"fmt"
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
		if unrepresentableName(name) {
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

// relOrFull renders a path relative to root, in canonical forward-slash form,
// for user-facing reporting and as a Manifest key. It falls back to the absolute
// path if the path cannot be made relative.
func relOrFull(root, full string) string {
	if rel, err := filepath.Rel(root, full); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(full)
}

// unrepresentableName reports whether a directory entry's name cannot be held in
// a tree object (it contains a newline or a slash). Snapshot and Scan share this
// predicate so the read-only scan skips exactly what a commit would skip.
func unrepresentableName(name string) bool {
	return strings.ContainsAny(name, "\n/")
}

// fileMode returns the tree mode for a regular file: executable when any execute
// bit is set, a plain file otherwise. Shared by Snapshot and Scan so both agree
// on a file's mode.
func fileMode(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o111 != 0 {
		return objects.ModeExec, nil
	}
	return objects.ModeFile, nil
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

	mode, err := fileMode(path)
	if err != nil {
		return objects.TreeEntry{}, err
	}
	return objects.TreeEntry{Mode: mode, Kind: objects.KindBlob, ID: id, Name: name}, nil
}

// Entry is one file in a Manifest: its mode and the id of its content. Trees
// (directories) are not Manifest entries - a Manifest is flat.
type Entry struct {
	Mode string // ModeFile or ModeExec
	ID   string // blob id of the file's content
}

// Manifest is a flat view of a set of files, keyed by path relative to the root
// in forward-slash form. Both a working tree (via Scan) and a committed tree
// (via TreeManifest) reduce to a Manifest, so kit status and kit diff can
// compare the two as like against like.
type Manifest map[string]Entry

// Scan produces a Manifest of the working tree rooted at root without writing
// anything to the object store: each file's id is computed, not stored. It is
// the read-only twin of Snapshot and applies the identical skip rules, so a file
// Scan reports is exactly a file a commit would record. skipped lists paths that
// cannot be represented (symlinks, special files, unrepresentable names),
// matching Snapshot.
func Scan(root string) (Manifest, []string, error) {
	m := make(Manifest)
	var skipped []string
	if err := scanDir(root, root, m, &skipped); err != nil {
		return nil, nil, err
	}
	return m, skipped, nil
}

// scanDir records every representable file under dir into m, recursing into
// subdirectories. Its skip decisions mirror snapshotDir exactly.
func scanDir(root, dir string, m Manifest, skipped *[]string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == repo.MetaDir {
			continue // never scan the repository's own metadata
		}
		full := filepath.Join(dir, name)

		if unrepresentableName(name) {
			*skipped = append(*skipped, relOrFull(root, full))
			continue
		}

		switch typ := entry.Type(); {
		case typ.IsDir():
			if err := scanDir(root, full, m, skipped); err != nil {
				return err
			}
		case typ.IsRegular():
			content, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			mode, err := fileMode(full)
			if err != nil {
				return err
			}
			m[relOrFull(root, full)] = Entry{Mode: mode, ID: objects.ID(objects.KindBlob, content)}
		default:
			*skipped = append(*skipped, relOrFull(root, full))
		}
	}
	return nil
}

// TreeManifest flattens a stored tree (and its subtrees) into a Manifest keyed
// by path relative to the tree root. It is the committed-history twin of Scan,
// so kit status and kit diff can compare the working tree against a commit as
// two Manifests. The tree id must reference a stored tree object.
func TreeManifest(store *objects.Store, treeID string) (Manifest, error) {
	m := make(Manifest)
	if err := flattenTree(store, treeID, "", m); err != nil {
		return nil, err
	}
	return m, nil
}

// WriteManifest writes a flat Manifest back into the object store as a tree of
// nested tree objects and returns the id of the root tree. It is the inverse of
// TreeManifest: for any manifest m derived from a stored tree,
// TreeManifest(store, WriteManifest(store, m)) reproduces m. It is what turns
// the merged Manifest that MergeManifests produces into the tree a merge commit
// records - the last primitive between the tree-level merge and the porcelain.
//
// Only the tree objects are written here. Every entry's blob is assumed already
// present in the store, which holds for both of WriteManifest's callers:
// Snapshot writes each blob as it walks, and MergeManifests writes every merged
// or conflict-marker blob before returning its manifest. WriteManifest therefore
// never needs to read blob content - a tree entry references a blob by id alone.
// An empty manifest yields the empty string, matching Snapshot's "nothing to
// record" tree id (and callers must not hand "" to TreeManifest).
//
// Contract: the manifest must be free of file/directory (D/F) conflicts - no key
// may be a strict path-prefix of another (e.g. both "a" and "a/b"). Such a
// manifest cannot be encoded as a tree (a directory cannot hold a file and a
// subdirectory of the same name), and WriteManifest surfaces it as EncodeTree's
// duplicate-name error rather than corrupting the tree. This never arises from a
// single committed tree, but MergeManifests can synthesize it by taking a
// one-sided add of "a" from one branch and a one-sided add of "a/b" from the
// other; detecting that D/F conflict before calling WriteManifest is the
// porcelain's job, not this primitive's.
func WriteManifest(store *objects.Store, m Manifest) (string, error) {
	// Partition this level's keys into direct files (a single path component)
	// and subdirectories (a component followed by a remainder), then recurse into
	// each subdirectory. The remainder is re-keyed so the recursion sees a
	// manifest rooted at that subdirectory.
	files := make(map[string]Entry)
	subdirs := make(map[string]Manifest)
	for path, e := range m {
		if i := strings.IndexByte(path, '/'); i >= 0 {
			dir, rest := path[:i], path[i+1:]
			if subdirs[dir] == nil {
				subdirs[dir] = make(Manifest)
			}
			subdirs[dir][rest] = e
		} else {
			files[path] = e
		}
	}

	var entries []objects.TreeEntry
	for name, e := range files {
		entries = append(entries, objects.TreeEntry{Mode: e.Mode, Kind: objects.KindBlob, ID: e.ID, Name: name})
	}
	for name, sub := range subdirs {
		id, err := WriteManifest(store, sub)
		if err != nil {
			return "", err
		}
		// A sub-manifest only exists because a path was routed into it, so it is
		// never empty and id is never "". EncodeTree sorts entries by name, so
		// the append order here does not affect the resulting id.
		entries = append(entries, objects.TreeEntry{Mode: objects.ModeDir, Kind: objects.KindTree, ID: id, Name: name})
	}

	if len(entries) == 0 {
		return "", nil
	}
	encoded, err := objects.EncodeTree(entries)
	if err != nil {
		return "", err
	}
	return store.Write(objects.KindTree, encoded)
}

// flattenTree reads the tree treeID and records its blob entries into m under
// prefix, recursing into subtrees so the resulting Manifest is flat.
func flattenTree(store *objects.Store, treeID, prefix string, m Manifest) error {
	kind, content, err := store.Read(treeID)
	if err != nil {
		return err
	}
	if kind != objects.KindTree {
		return fmt.Errorf("object %s is a %s, not a tree", treeID, kind)
	}
	entries, err := objects.DecodeTree(content)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := e.Name
		if prefix != "" {
			path = prefix + "/" + e.Name
		}
		switch e.Kind {
		case objects.KindTree:
			if err := flattenTree(store, e.ID, path, m); err != nil {
				return err
			}
		case objects.KindBlob:
			m[path] = Entry{Mode: e.Mode, ID: e.ID}
		}
	}
	return nil
}
