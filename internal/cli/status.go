package cli

import (
	"errors"
	"fmt"
	"sort"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/worktree"
)

const statusUsage = "kit status"

var statusCmd = &Command{
	Name:    "status",
	Summary: "Show what has changed since the last commit",
	Usage:   statusUsage,
	Run:     runStatus,
}

// changeKind labels how a file differs between the last commit and the working
// tree. kit has no staging area, so there is a single kind of change - "does
// this file match the last commit?" - not git's staged/unstaged split.
type changeKind int

const (
	added    changeKind = iota // in the working tree, not in the last commit
	modified                   // in both, but content or mode differs
	deleted                    // in the last commit, gone from the working tree
)

// label is the aligned, human-readable name printed for a change kind.
func (k changeKind) label() string {
	switch k {
	case added:
		return "new:"
	case modified:
		return "modified:"
	default:
		return "deleted:"
	}
}

// change is one path that differs between the last commit and the working tree.
type change struct {
	path string
	kind changeKind
}

func runStatus(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", statusUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	store := objects.NewStore(l.ObjectsDir())

	committed, unborn, err := committedManifest(l, store)
	if err != nil {
		return err
	}

	// Scan the whole repository (l.Root), not just the current directory, so
	// status reports exactly what a commit from here would capture. The scan is
	// read-only: it computes ids without writing to the object store.
	working, skipped, err := worktree.Scan(l.Root)
	if err != nil {
		return err
	}

	writeBranchLine(env, l, unborn)
	changes := diffManifests(committed, working)
	reportStatus(env, changes, skipped, unborn)
	return nil
}

// committedManifest returns the Manifest of the commit HEAD points at, along
// with whether the branch is unborn (no commits yet). An unborn branch has an
// empty committed manifest, so every working-tree file reads as new.
func committedManifest(l repo.Layout, store *objects.Store) (worktree.Manifest, bool, error) {
	id, err := repo.ResolveHead(l)
	if errors.Is(err, repo.ErrRefNotFound) {
		return worktree.Manifest{}, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	c, err := readCommit(store, id)
	if err != nil {
		return nil, false, err
	}
	m, err := worktree.TreeManifest(store, c.Tree)
	if err != nil {
		return nil, false, err
	}
	return m, false, nil
}

// diffManifests compares the committed and working manifests and returns the
// changes sorted by path. A file present in both is a change only when its id or
// mode differs; a 644->755 flip with identical content is a real change.
func diffManifests(committed, working worktree.Manifest) []change {
	var changes []change
	for path, w := range working {
		c, ok := committed[path]
		switch {
		case !ok:
			changes = append(changes, change{path, added})
		case c != w:
			changes = append(changes, change{path, modified})
		}
	}
	for path := range committed {
		if _, ok := working[path]; !ok {
			changes = append(changes, change{path, deleted})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].path < changes[j].path })
	return changes
}

// writeBranchLine prints which branch HEAD is on (or that HEAD is detached),
// noting when the branch has no commits yet.
func writeBranchLine(env *Env, l repo.Layout, unborn bool) {
	head, err := repo.ReadHead(l)
	if err != nil || !head.Symbolic {
		id, _ := repo.ResolveHead(l)
		fmt.Fprintf(env.Stdout, "HEAD detached at %s\n", describeID(id))
		return
	}
	branch := branchName(head.Ref)
	if unborn {
		fmt.Fprintf(env.Stdout, "On branch %s (no commits yet)\n", branch)
		return
	}
	fmt.Fprintf(env.Stdout, "On branch %s\n", branch)
}

// reportStatus prints the single list of changes - kit's answer to git's
// three-way staged/unstaged/untracked split - followed by any skipped paths.
func reportStatus(env *Env, changes []change, skipped []string, unborn bool) {
	if len(changes) == 0 {
		if unborn {
			fmt.Fprintln(env.Stdout, "Nothing to commit; the working tree is empty.")
		} else {
			fmt.Fprintln(env.Stdout, "Nothing to commit; the working tree matches the last commit.")
		}
		writeSkipped(env, skipped)
		return
	}

	if unborn {
		fmt.Fprintln(env.Stdout, "\nUntracked - there is no prior commit, so every file is new:")
	} else {
		fmt.Fprintln(env.Stdout, "\nChanges since the last commit:")
	}
	for _, c := range changes {
		fmt.Fprintf(env.Stdout, "  %-9s %s\n", c.kind.label(), c.path)
	}
	fmt.Fprintf(env.Stdout, "\n%s. Run \"kit commit -m <message>\" to record %s.\n",
		countPhrase(len(changes)), pluralIt(len(changes)))
	writeSkipped(env, skipped)
}

// writeSkipped lists paths the snapshot could not represent, so status is honest
// about what a commit from here would leave out.
func writeSkipped(env *Env, skipped []string) {
	if len(skipped) == 0 {
		return
	}
	sort.Strings(skipped)
	fmt.Fprintln(env.Stdout, "\nSkipped (symlinks and special files are not yet supported):")
	for _, p := range skipped {
		fmt.Fprintf(env.Stdout, "  %s\n", p)
	}
}

// branchName strips the refs/heads/ prefix from a branch ref for display.
func branchName(ref string) string {
	const prefix = "refs/heads/"
	if len(ref) > len(prefix) && ref[:len(prefix)] == prefix {
		return ref[len(prefix):]
	}
	return ref
}

// countPhrase renders the change count as a short sentence fragment.
func countPhrase(n int) string {
	if n == 1 {
		return "1 file changed"
	}
	return fmt.Sprintf("%d files changed", n)
}

// pluralIt agrees the trailing pronoun with the change count.
func pluralIt(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}
