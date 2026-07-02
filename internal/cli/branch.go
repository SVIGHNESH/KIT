package cli

import (
	"errors"
	"fmt"
	"sort"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

const (
	branchUsage       = "kit branch [name] | kit branch -d <name>"
	branchDeleteUsage = "kit branch -d <name>"
)

var branchCmd = &Command{
	Name:    "branch",
	Summary: "List, create, or delete branches",
	Usage:   branchUsage,
	Run:     runBranch,
}

// runBranch is deliberately several clearly separate operations, not git's one
// overloaded verb: with no argument it lists branches, with a name it creates
// one, and with "-d <name>" it deletes one. Switching branches is a different
// command (kit switch), because listing, creating, deleting, and moving between
// branches are unrelated jobs that should not share a verb.
func runBranch(env *Env, args []string) error {
	if len(args) > 0 && args[0] == "-d" {
		return deleteBranch(env, args[1:])
	}
	switch len(args) {
	case 0:
		return listBranchesCmd(env)
	case 1:
		return createBranch(env, args[0])
	default:
		return fmt.Errorf("usage: %s", branchUsage)
	}
}

// listBranchesCmd prints every branch, marking the current one with "*". The
// current branch is shown even when it is unborn (a fresh repo is on a branch
// with no commits yet): git prints nothing there, hiding which branch you are
// on, whereas kit lists it with a "(no commits yet)" note.
func listBranchesCmd(env *Env) error {
	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	names, err := repo.ListBranches(l)
	if err != nil {
		return err
	}

	head, err := repo.ReadHead(l)
	if err != nil {
		return err
	}
	current := ""
	if head.Symbolic {
		current = branchName(head.Ref)
	}

	// The current branch may be unborn - named by HEAD but not yet in refs/heads.
	// Fold it into the sorted display so it is never omitted.
	unbornCurrent := current != "" && !containsString(names, current)
	if unbornCurrent {
		names = append(names, current)
		sort.Strings(names)
	}

	if len(names) == 0 {
		fmt.Fprintln(env.Stdout, "No branches yet. Run \"kit commit -m <message>\" to start one.")
		return nil
	}

	for _, name := range names {
		marker := "  "
		note := ""
		if name == current {
			marker = "* "
			if unbornCurrent {
				note = " (no commits yet)"
			}
		}
		fmt.Fprintf(env.Stdout, "%s%s%s\n", marker, name, note)
	}
	return nil
}

// createBranch creates a new branch pointing at the commit HEAD resolves to,
// without switching to it (that is kit switch's job). The name is validated
// before any filesystem access, so a traversal attempt like "../../evil" is
// rejected before it can reach the ref path.
func createBranch(env *Env, name string) error {
	if err := repo.ValidBranchName(name); err != nil {
		return err
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}

	ref := repo.BranchRef(name)
	if _, err := repo.ReadRef(l, ref); err == nil {
		return fmt.Errorf("branch %q already exists", name)
	} else if !errors.Is(err, repo.ErrRefNotFound) {
		return err
	}

	// A branch is a pointer to a commit, so there must be one to point at. On an
	// unborn branch there is no commit yet.
	id, err := repo.ResolveHead(l)
	if errors.Is(err, repo.ErrRefNotFound) {
		return errors.New("cannot create a branch before the first commit")
	}
	if err != nil {
		return err
	}

	if err := repo.UpdateRef(l, ref, id); err != nil {
		return err
	}

	fmt.Fprintf(env.Stdout, "Created branch %s at %s\n", name, describeID(id))
	return nil
}

// deleteBranch removes a branch. Unlike git, kit has a single delete verb with
// no -d/-D distinction: git needs the split (and the reflog) because deleting a
// branch can silently lose commits, so it makes you assert you mean it. kit
// instead makes deletion safe by making it undoable - the deletion is recorded
// in the operation journal before the ref is removed, so kit undo can bring the
// branch back exactly where it was.
func deleteBranch(env *Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: %s", branchDeleteUsage)
	}
	name := args[0]

	// Validate before any filesystem access. This is a security boundary: the
	// deletion sink is os.Remove on a path built by joining name onto .kit, so an
	// unvalidated "../../HEAD" would resolve to .kit/HEAD and delete it. Rejecting
	// traversal here closes that hole for the removal path just as it does for
	// creation.
	if err := repo.ValidBranchName(name); err != nil {
		return err
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}

	ref := repo.BranchRef(name)

	// Refuse to delete the branch HEAD is on: it would leave HEAD naming a ref
	// that no longer exists, stranding you on an unborn branch. Under a detached
	// HEAD there is no current branch, so any branch may be deleted.
	head, err := repo.ReadHead(l)
	if err != nil {
		return err
	}
	if head.Symbolic && head.Ref == ref {
		return fmt.Errorf("cannot delete branch %q: it is the current branch (switch to another branch first)", name)
	}

	// The branch must be born. Deleting a ref that does not exist is an error, not
	// a silent no-op, so a typo'd name is caught rather than pretended away.
	id, err := repo.ReadRef(l, ref)
	if errors.Is(err, repo.ErrRefNotFound) {
		return fmt.Errorf("branch %q does not exist", name)
	}
	if err != nil {
		return err
	}

	// Record the deletion BEFORE removing the ref. For a commit the journal is
	// post-hoc bookkeeping (the commit object is durable on its own), so a failed
	// journal write only makes the commit invisible to undo. For a deletion the
	// journal entry is the precondition for safety: the branch's recoverability
	// lives entirely in it, so if we cannot record the deletion we must not
	// perform it - otherwise "run kit undo to bring it back" would be a lie. If
	// the ref removal below then fails, the journal holds an entry for a deletion
	// that did not happen, which is self-neutralizing: undo's safety check sees
	// the ref still holds id (not the recorded empty New) and refuses, so nothing
	// is corrupted.
	if _, jerr := journal.Append(l.JournalFile(), journal.Entry{
		Op:      journal.OpBranchDelete,
		Time:    env.now(),
		Summary: fmt.Sprintf("delete branch %s (was %s)", name, describeID(id)),
		Changes: []journal.Change{{Ref: ref, Old: id, New: ""}},
	}); jerr != nil {
		return fmt.Errorf("could not record the deletion for undo; branch %q not deleted: %w", name, jerr)
	}

	if err := repo.DeleteRef(l, ref); err != nil {
		return err
	}

	fmt.Fprintf(env.Stdout, "Deleted branch %s (was %s). Run \"kit undo\" to bring it back.\n", name, describeID(id))
	return nil
}

// containsString reports whether s is in list.
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
