package cli

import (
	"errors"
	"fmt"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

const redoUsage = "kit redo"

var redoCmd = &Command{
	Name:    "redo",
	Summary: "Re-apply the most recently undone operation",
	Usage:   redoUsage,
	Run:     runRedo,
}

// runRedo re-applies the forward operation reversed by the most recent undo,
// completing the undo/redo pair. Like kit undo it only moves references and never
// touches the working tree, so redo can never lose work either.
func runRedo(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", redoUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}

	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		return err
	}
	target, ok := journal.RedoTarget(entries)
	if !ok {
		return errors.New("nothing to redo")
	}

	// Safety mirrors undo: every ref the operation originally changed must still
	// hold the value the undo left it at (the operation's Old value). If a ref has
	// moved since - typically a new commit made after the undo - re-applying would
	// silently discard that work, so refuse and explain instead.
	for _, ch := range target.Changes {
		cur, err := currentRef(l, ch.Ref)
		if err != nil {
			return err
		}
		if cur != ch.Old {
			return fmt.Errorf("refusing to redo %s: %s has moved since then (expected %s, found %s)",
				target.Summary, ch.Ref, describeID(ch.Old), describeID(cur))
		}
	}

	// Re-apply each change in its original forward direction: advance the ref to
	// New, or delete it again when the operation had removed it (a branch delete).
	for _, ch := range target.Changes {
		if ch.New == "" {
			if err := repo.DeleteRef(l, ch.Ref); err != nil {
				return err
			}
		} else if err := repo.UpdateRef(l, ch.Ref, ch.New); err != nil {
			return err
		}
	}

	if _, jerr := journal.Append(l.JournalFile(), journal.Entry{
		Op:      journal.OpRedo,
		Time:    env.now(),
		Summary: "redo " + target.Summary,
		Changes: target.Changes,
		Redoes:  target.Seq,
	}); jerr != nil {
		fmt.Fprintf(env.Stderr, "kit redo: warning: could not record this redo in the operation journal: %v\n", jerr)
	}

	reportRedo(env, target)
	return nil
}

// reportRedo prints a summary mirroring reportUndo: it re-applied the operation
// by moving a branch pointer and left the working tree exactly as it was.
func reportRedo(env *Env, target journal.Entry) {
	fmt.Fprintf(env.Stdout, "Redid %s\n", target.Summary)
	for _, ch := range target.Changes {
		if ch.New == "" {
			fmt.Fprintf(env.Stdout, "  %s is now deleted\n", ch.Ref)
		} else {
			fmt.Fprintf(env.Stdout, "  %s -> %s\n", ch.Ref, describeID(ch.New))
		}
	}
	fmt.Fprintln(env.Stdout, "Your working tree is unchanged.")
}
