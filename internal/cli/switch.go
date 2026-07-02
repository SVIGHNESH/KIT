package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/worktree"
)

const switchUsage = "kit switch <branch>"

var switchCmd = &Command{
	Name:    "switch",
	Summary: "Move to another branch, updating the working tree",
	Usage:   switchUsage,
	Run:     runSwitch,
}

// runSwitch moves HEAD to an existing branch and materializes that branch's
// snapshot into the working tree. It is the counterpart to kit branch: git
// overloads "checkout" to create, switch, and restore files, whereas kit keeps
// those as separate, predictably named verbs. Switching is guarded by kit's
// safety rule - it refuses when the working tree has uncommitted changes,
// because overwriting them would lose work with no commit to recover from.
func runSwitch(env *Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: %s", switchUsage)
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

	// The target branch must already exist: creating a branch is kit branch's
	// job, not a hidden side effect of switching.
	ref := repo.BranchRef(name)
	targetID, err := repo.ReadRef(l, ref)
	if errors.Is(err, repo.ErrRefNotFound) {
		return fmt.Errorf("no branch named %q; create it first with \"kit branch %s\"", name, name)
	}
	if err != nil {
		return err
	}

	head, err := repo.ReadHead(l)
	if err != nil {
		return err
	}
	if head.Symbolic && head.Ref == ref {
		fmt.Fprintf(env.Stdout, "Already on branch %s\n", name)
		return nil
	}

	// Safety, the whole point of switch: refuse if the working tree differs from
	// the current commit. Materializing the target would overwrite those changes,
	// and with no staging area and no commit holding them, they would be lost.
	// Every fallible read and the refusal check happen here, before the first
	// byte of the working tree is written.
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

	// Materialize first, then move HEAD. If materialization fails partway, HEAD
	// still names the old branch and kit status shows the mismatch honestly;
	// moving HEAD first would make a failed switch look clean while the files on
	// disk disagree with what HEAD claims.
	if err := worktree.Checkout(store, l.Root, working, target); err != nil {
		return err
	}
	if err := repo.SetHeadBranch(l, ref); err != nil {
		return err
	}

	fmt.Fprintf(env.Stdout, "Switched to branch %s\n", name)
	for _, p := range skipped {
		fmt.Fprintf(env.Stderr, "kit switch: left %s untouched (symlinks and special files are not yet supported)\n", p)
	}
	return nil
}

// uncommittedChangesError explains the refusal to switch and lists the changes
// that would be lost, pointing at the two safe ways forward.
func uncommittedChangesError(changes []change) error {
	var b strings.Builder
	b.WriteString("you have uncommitted changes that switching would overwrite:\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "  %-9s %s\n", c.kind.label(), c.path)
	}
	b.WriteString("commit them with \"kit commit -m <message>\", or undo them, before switching")
	return errors.New(b.String())
}
