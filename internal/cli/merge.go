package cli

import (
	"errors"
	"fmt"

	"github.com/openencrypt/kit/internal/history"
	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/worktree"
)

const mergeUsage = "kit merge <branch>"

var mergeCmd = &Command{
	Name:    "merge",
	Summary: "Merge another branch into the current one",
	Usage:   mergeUsage,
	Run:     runMerge,
}

// runMerge joins another branch into the current one. This iteration handles the
// two cases the commit graph alone decides - the merge is already contained
// ("Already up to date") or a fast-forward - and refuses a genuine divergence,
// where a three-way merge is still on the roadmap. It always merges into the
// branch HEAD is on, so a detached HEAD (which has no branch to advance) is
// refused, consistent with kit commit.
func runMerge(env *Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: %s", mergeUsage)
	}
	name := args[0]
	if err := repo.ValidBranchName(name); err != nil {
		return err
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	store := objects.NewStore(l.ObjectsDir())

	ref := repo.BranchRef(name)
	targetID, err := repo.ReadRef(l, ref)
	if errors.Is(err, repo.ErrRefNotFound) {
		return fmt.Errorf("no branch named %q", name)
	}
	if err != nil {
		return err
	}

	head, err := repo.ReadHead(l)
	if err != nil {
		return err
	}
	if !head.Symbolic {
		return errors.New("cannot merge while HEAD is detached (not yet supported)")
	}
	if head.Ref == ref {
		return errors.New("cannot merge a branch into itself")
	}
	current := branchName(head.Ref)

	headID, err := repo.ReadRef(l, head.Ref)
	if errors.Is(err, repo.ErrRefNotFound) {
		return errors.New("the current branch has no commits yet; make a commit before merging")
	}
	if err != nil {
		return err
	}

	// Classify the merge from the commit graph. If the target is already in the
	// current branch's history there is nothing to do. If the current commit is
	// in the target's history the merge is a fast-forward - the branch pointer
	// just advances. Otherwise the branches have diverged and need a real
	// three-way merge, which kit does not do yet.
	if targetID == headID {
		fmt.Fprintln(env.Stdout, "Already up to date.")
		return nil
	}
	contained, err := history.IsAncestor(store, targetID, headID)
	if err != nil {
		return err
	}
	if contained {
		fmt.Fprintln(env.Stdout, "Already up to date.")
		return nil
	}
	fastForward, err := history.IsAncestor(store, headID, targetID)
	if err != nil {
		return err
	}
	if !fastForward {
		return fmt.Errorf("%s and %s have diverged; a three-way merge is not yet supported", current, name)
	}

	return fastForwardMerge(env, l, store, head.Ref, current, name, headID, targetID)
}

// fastForwardMerge advances the current branch to targetID and materializes that
// snapshot into the working tree. Like kit switch it must refuse a dirty tree
// first - there is no commit holding those changes, so overwriting them would
// lose work - and every fallible read happens before the first byte is written.
func fastForwardMerge(env *Env, l repo.Layout, store *objects.Store, ref, current, name, headID, targetID string) error {
	committed, _, err := committedManifest(l, store)
	if err != nil {
		return err
	}
	working, skipped, err := worktree.Scan(l.Root)
	if err != nil {
		return err
	}
	if changes := diffManifests(committed, working); len(changes) > 0 {
		return uncommittedChangesError(changes)
	}

	targetCommit, err := readCommit(store, targetID)
	if err != nil {
		return err
	}
	target, err := worktree.TreeManifest(store, targetCommit.Tree)
	if err != nil {
		return err
	}

	// Materialize the working tree first, then advance the branch. If
	// materialization fails partway, the branch still points at the old commit,
	// so kit status shows the mismatch honestly rather than looking clean.
	if err := worktree.Checkout(store, l.Root, working, target); err != nil {
		return err
	}
	if err := repo.UpdateRef(l, ref, targetID); err != nil {
		return err
	}

	// Record the branch move so kit undo can reverse it. This is the decisive
	// difference from kit switch: switch moves no branch tip (only HEAD between
	// branches) and so has nothing for undo's ref machinery to reverse, whereas
	// a fast-forward advances the current branch - a history change of the same
	// kind as a commit - and is journaled the same way. Undo reverses it by
	// moving the ref back without touching the working tree, exactly as it
	// reverses a commit; a failed journal write only makes this one merge
	// invisible to undo, so it warns rather than failing the completed merge.
	if _, jerr := journal.Append(l.JournalFile(), journal.Entry{
		Op:      journal.OpMerge,
		Time:    env.now(),
		Summary: fmt.Sprintf("merge %s into %s (fast-forward)", name, current),
		Changes: []journal.Change{{Ref: ref, Old: headID, New: targetID}},
	}); jerr != nil {
		fmt.Fprintf(env.Stderr, "kit merge: warning: could not record this merge in the operation journal (kit undo will not see it): %v\n", jerr)
	}

	fmt.Fprintf(env.Stdout, "Updating %s..%s\n", headID[:10], targetID[:10])
	fmt.Fprintf(env.Stdout, "Fast-forward: %s now matches %s\n", current, name)
	for _, p := range skipped {
		fmt.Fprintf(env.Stderr, "kit merge: left %s untouched (symlinks and special files are not yet supported)\n", p)
	}
	return nil
}
