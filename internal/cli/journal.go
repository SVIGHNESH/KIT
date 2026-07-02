package cli

import (
	"fmt"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/repo"
)

const journalUsage = "kit journal"

var journalCmd = &Command{
	Name:    "journal",
	Summary: "Show the operation journal and what kit undo will reverse next",
	Usage:   journalUsage,
	Run:     runJournal,
}

// journalDateLayout renders an operation's timestamp compactly. The journal is a
// record of when things happened, so a plain, sortable date reads better here
// than the full RFC-style line kit log prints for authored commits.
const journalDateLayout = "2006-01-02 15:04:05"

// runJournal prints the operation journal newest first - kit's honest, readable
// answer to git's reflog. Every history-changing operation is shown, including
// the undos themselves; the entry a fresh kit undo would reverse is marked, and
// already-undone entries are labelled so the undo/redo state is never a mystery.
func runJournal(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", journalUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}

	entries, err := journal.Read(l.JournalFile())
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Fprintln(env.Stdout, "No operations recorded yet.")
		return nil
	}

	// The "next undo" marker and the "undone" labels are both driven by the very
	// functions kit undo uses (Target and its Undone set), so the journal can
	// never point at a different entry than undo would actually reverse.
	target, hasTarget := journal.Target(entries)
	undone := journal.Undone(entries)

	fmt.Fprintln(env.Stdout, "Operation journal (newest first):")
	fmt.Fprintln(env.Stdout)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		line := fmt.Sprintf("  #%d  %s  %s", e.Seq, e.Time.Format(journalDateLayout), e.Summary)
		switch {
		case hasTarget && e.Seq == target.Seq:
			line += "   <- kit undo will reverse this"
		case undone[e.Seq]:
			line += "   (undone)"
		}
		fmt.Fprintln(env.Stdout, line)
	}
	return nil
}
