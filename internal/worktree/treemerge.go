package worktree

import (
	"fmt"
	"sort"
	"strings"

	"github.com/openencrypt/kit/internal/merge"
	"github.com/openencrypt/kit/internal/objects"
)

// MergeResult is the outcome of reconciling two branches' file manifests
// (ours and theirs) against their common ancestor (base).
//
// Manifest is the merged tree as a flat path -> entry map, ready to hand
// straight to Checkout: a path both branches left in place carries the winning
// blob, a path only one side changed carries that side's blob, a path both
// changed but that merged line-by-line carries a freshly written merged blob,
// and a path that conflicted carries a blob holding git-style conflict markers
// so the working tree can be materialized for a human to resolve. A path the
// merge deletes is simply absent from the map.
//
// Conflicts lists, in sorted path order, every path that could not be
// reconciled cleanly - a both-modified text overlap, an add/add, a
// modify/delete, a both-modified binary, or a mode disagreement. It is what the
// porcelain reports, and its being non-empty is the reason the porcelain must
// stop and let the user resolve rather than writing a merge commit.
type MergeResult struct {
	Manifest  Manifest
	Conflicts []string
}

// MergeManifests performs the tree-level three-way merge that sits between the
// commit graph and the line-level engine. Given the flat manifests of the merge
// base, the current branch (ours) and the branch being merged (theirs), it
// decides per path whether each side added, deleted, modified or re-moded the
// file, and reconciles the two sides:
//
//   - a path only one side changed is taken from that side;
//   - a path both sides changed the same way is taken as-is;
//   - a path both sides changed differently is merged line-by-line through
//     merge.Merge3 when it is text, or reported as a whole-file conflict when
//     either version is binary;
//   - a path one side modified and the other deleted is a conflict (the modified
//     content is kept so the user sees what they would lose);
//   - the file mode is reconciled the same three-way way as the content.
//
// Conflicting content is rendered with oursLabel and theirsLabel as the branch
// names in the markers. Every merged or conflict-marker blob is written back to
// store, so MergeResult.Manifest references only stored objects and Checkout can
// materialize it directly.
//
// The three manifests must derive from committed trees (via TreeManifest), so
// they never contain symlinks or otherwise unrepresentable entries - those are
// excluded at snapshot time, not here.
//
// Two boundaries are deliberately left to the porcelain. MergeManifests takes a
// SINGLE base, so a criss-cross history (which history.MergeBase can report as
// two or more bases) must first be reduced to one synthetic base. And kit
// records no merge-in-progress state (there is no MERGE_HEAD), so when Conflicts
// is non-empty the porcelain must stop after materializing the markers; the
// second parent of the eventual merge commit is the porcelain's responsibility
// to record, not this engine's.
func MergeManifests(store *objects.Store, base, ours, theirs Manifest, oursLabel, theirsLabel string) (MergeResult, error) {
	merged := make(Manifest)
	var conflicts []string

	// unionPaths is sorted, so conflicts is collected in sorted order too.
	for _, path := range unionPaths(base, ours, theirs) {
		bo, bOK := base[path]
		oo, oOK := ours[path]
		to, tOK := theirs[path]

		switch {
		case !oOK && !tOK:
			// Absent on both sides (deleted by both, or a path only base held):
			// the merged tree has no such entry.

		case oOK && !tOK:
			// Present in ours, absent in theirs.
			switch {
			case !bOK:
				merged[path] = oo // added only by ours
			case entryEqual(oo, bo):
				// unchanged in ours, deleted in theirs -> take the deletion
			default:
				// modified in ours, deleted in theirs -> modify/delete conflict
				merged[path] = oo
				conflicts = append(conflicts, path)
			}

		case !oOK && tOK:
			// Present in theirs, absent in ours (the mirror image).
			switch {
			case !bOK:
				merged[path] = to // added only by theirs
			case entryEqual(to, bo):
				// unchanged in theirs, deleted in ours -> take the deletion
			default:
				// deleted in ours, modified in theirs -> delete/modify conflict
				merged[path] = to
				conflicts = append(conflicts, path)
			}

		default: // present on both sides
			switch {
			case entryEqual(oo, to):
				merged[path] = oo // both sides agree (unchanged, same edit, or same add)
			case bOK && entryEqual(oo, bo):
				merged[path] = to // ours unchanged, theirs changed -> take theirs
			case bOK && entryEqual(to, bo):
				merged[path] = oo // theirs unchanged, ours changed -> take ours
			default:
				// Both sides changed the path differently (or both added it
				// differently): reconcile the content and the mode.
				entry, conflicted, err := mergeFile(store, bo, bOK, oo, to, oursLabel, theirsLabel)
				if err != nil {
					return MergeResult{}, err
				}
				merged[path] = entry
				if conflicted {
					conflicts = append(conflicts, path)
				}
			}
		}
	}

	return MergeResult{Manifest: merged, Conflicts: conflicts}, nil
}

// mergeFile reconciles a single path both sides changed differently. It reads
// the three blob contents, merges the text through merge.Merge3 (or reports a
// whole-file conflict when any version is binary), reconciles the mode, writes
// the resulting blob, and returns the merged entry plus whether the result is a
// conflict a human must resolve.
func mergeFile(store *objects.Store, bo Entry, bOK bool, oo, to Entry, oursLabel, theirsLabel string) (Entry, bool, error) {
	oursContent, err := readBlobContent(store, oo.ID)
	if err != nil {
		return Entry{}, false, err
	}
	theirsContent, err := readBlobContent(store, to.ID)
	if err != nil {
		return Entry{}, false, err
	}
	var baseContent []byte
	if bOK {
		baseContent, err = readBlobContent(store, bo.ID)
		if err != nil {
			return Entry{}, false, err
		}
	}

	mode, modeConflict := mergeMode(bo, bOK, oo, to)

	// Binary content cannot be line-merged - markers and line reconciliation are
	// meaningless there - so report a whole-file conflict and keep ours' content
	// in the working tree, the way git surfaces a binary conflict.
	if merge.IsBinary(baseContent) || merge.IsBinary(oursContent) || merge.IsBinary(theirsContent) {
		return Entry{Mode: mode, ID: oo.ID}, true, nil
	}

	res := merge.Merge3(merge.SplitLines(baseContent), merge.SplitLines(oursContent), merge.SplitLines(theirsContent))
	content := strings.Join(res.Render(oursLabel, theirsLabel), "")
	id, err := store.Write(objects.KindBlob, []byte(content))
	if err != nil {
		return Entry{}, false, err
	}
	return Entry{Mode: mode, ID: id}, !res.Clean() || modeConflict, nil
}

// mergeMode reconciles a file's mode the same three-way way as its content: if
// both sides agree it wins; if only one side changed it from base the changed
// mode wins; if both changed it differently the mode is a conflict and ours'
// mode is kept.
func mergeMode(bo Entry, bOK bool, oo, to Entry) (mode string, conflict bool) {
	switch {
	case oo.Mode == to.Mode:
		return oo.Mode, false
	case bOK && oo.Mode == bo.Mode:
		return to.Mode, false // ours kept base's mode, theirs changed it
	case bOK && to.Mode == bo.Mode:
		return oo.Mode, false // theirs kept base's mode, ours changed it
	default:
		return oo.Mode, true // both changed the mode differently (or both added it)
	}
}

// entryEqual reports whether two manifest entries are identical in both content
// and mode - the test for "this side left the path unchanged".
func entryEqual(a, b Entry) bool { return a.ID == b.ID && a.Mode == b.Mode }

// unionPaths returns the sorted union of the keys of the three manifests, so
// MergeManifests visits every path exactly once in deterministic order.
func unionPaths(a, b, c Manifest) []string {
	set := make(map[string]struct{})
	for p := range a {
		set[p] = struct{}{}
	}
	for p := range b {
		set[p] = struct{}{}
	}
	for p := range c {
		set[p] = struct{}{}
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// readBlobContent reads a stored object and asserts it is a blob, returning its
// content.
func readBlobContent(store *objects.Store, id string) ([]byte, error) {
	kind, content, err := store.Read(id)
	if err != nil {
		return nil, err
	}
	if kind != objects.KindBlob {
		return nil, fmt.Errorf("object %s is a %s, not a blob", id, kind)
	}
	return content, nil
}
