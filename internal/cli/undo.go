package cli

import (
	"errors"
	"fmt"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

const undoUsage = "kit undo"

var undoCmd = &Command{
	Name:    "undo",
	Summary: "Safely reverse the most recent history-changing operation",
	Usage:   undoUsage,
	Run:     runUndo,
}

func runUndo(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", undoUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}

	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		return err
	}
	target, ok := journal.Target(entries)
	if !ok {
		return errors.New("nothing to undo")
	}

	// Safety is the whole point of undo: every ref the operation changed must
	// still hold the value that operation left. If a ref has moved since - a
	// newer commit, a manual edit - reversing to the old value would silently
	// discard that newer work, so refuse and explain instead.
	for _, ch := range target.Changes {
		cur, err := currentRef(l, ch.Ref)
		if err != nil {
			return err
		}
		if cur != ch.New {
			return fmt.Errorf("refusing to undo %s: %s has moved since then (expected %s, found %s)",
				target.Summary, ch.Ref, describeID(ch.New), describeID(cur))
		}
	}

	// Apply the inverse of each change: return every ref to its prior value,
	// deleting it when the operation had created it. The working tree is never
	// touched - undoing a commit cannot lose your files, because they are still
	// exactly the snapshot the commit recorded.
	inverse := make([]journal.Change, len(target.Changes))
	for i, ch := range target.Changes {
		if ch.Old == "" {
			if err := repo.DeleteRef(l, ch.Ref); err != nil {
				return err
			}
		} else if err := repo.UpdateRef(l, ch.Ref, ch.Old); err != nil {
			return err
		}
		inverse[i] = journal.Change{Ref: ch.Ref, Old: ch.New, New: ch.Old}
	}

	if _, jerr := journal.Append(l.JournalFile(), journal.Entry{
		Op:      journal.OpUndo,
		Time:    env.now(),
		Summary: "undo " + target.Summary,
		Changes: inverse,
		Undoes:  target.Seq,
	}); jerr != nil {
		fmt.Fprintf(env.Stderr, "kit undo: warning: could not record this undo in the operation journal: %v\n", jerr)
	}

	reportUndo(env, target)
	return nil
}

// currentRef returns the id a ref currently points at, or "" if it does not
// exist (an unborn branch), mapping ErrRefNotFound to the empty-string
// convention the journal uses for an absent ref.
func currentRef(l repo.Layout, ref string) (string, error) {
	id, err := repo.ReadRef(l, ref)
	if errors.Is(err, repo.ErrRefNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

// reportUndo prints a summary that leads with undo's guarantee: it moved a
// branch pointer and left the working tree exactly as it was.
func reportUndo(env *Env, target journal.Entry) {
	fmt.Fprintf(env.Stdout, "Undid %s\n", target.Summary)
	for _, ch := range target.Changes {
		if ch.Old == "" {
			fmt.Fprintf(env.Stdout, "  %s is now unborn (no commits)\n", ch.Ref)
		} else {
			fmt.Fprintf(env.Stdout, "  %s -> %s\n", ch.Ref, describeID(ch.Old))
		}
	}
	fmt.Fprintln(env.Stdout, "Your working tree is unchanged.")
}

// describeID renders a ref value for a message: a short id, or "(unborn)" for
// the empty value that means the ref does not exist.
func describeID(id string) string {
	switch {
	case id == "":
		return "(unborn)"
	case len(id) >= 10:
		return id[:10]
	default:
		return id
	}
}
