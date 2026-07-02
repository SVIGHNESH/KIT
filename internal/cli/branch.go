package cli

import (
	"errors"
	"fmt"
	"sort"

	"github.com/openencrypt/kit/internal/repo"
)

const branchUsage = "kit branch [name]"

var branchCmd = &Command{
	Name:    "branch",
	Summary: "List branches, or create a new one",
	Usage:   branchUsage,
	Run:     runBranch,
}

// runBranch is deliberately two clearly separate operations, not git's one
// overloaded verb: with no argument it lists branches, with a name it creates
// one. Switching branches is a different command (kit switch), because listing,
// creating, and moving between branches are unrelated jobs that should not share
// a verb.
func runBranch(env *Env, args []string) error {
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

// containsString reports whether s is in list.
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
