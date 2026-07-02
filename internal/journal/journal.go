// Package journal records kit's history-changing operations in an append-only
// log so that kit undo can safely reverse the most recent one.
//
// The journal is deliberately pure: it reads and writes a JSONL file and owns
// the Target policy (which operation a fresh undo would reverse), but it never
// touches references or the object store. Applying an operation's inverse - the
// ref-mutation policy and the safety checks around it - belongs to the porcelain
// (internal/cli), just as the signature format lives in internal/sig while the
// commit porcelain orchestrates it.
package journal

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// Operation kinds recorded in the journal. Op is the discriminator that keeps
// the format extensible: new history-changing commands add a new value here
// rather than a new field.
const (
	OpCommit       = "commit"
	OpMerge        = "merge"
	OpUndo         = "undo"
	OpRedo         = "redo"
	OpBranchDelete = "branch-delete"
)

// Change records one reference transition an operation made: Ref moved from Old
// to New. An empty Old means the ref did not exist before (an unborn branch);
// an empty New means the operation removed the ref. Undo reverses a change by
// restoring Old.
type Change struct {
	Ref string `json:"ref"`
	Old string `json:"old"`
	New string `json:"new"`
}

// Entry is one record in the operation journal.
type Entry struct {
	Seq     int       `json:"seq"`
	Op      string    `json:"op"`
	Time    time.Time `json:"time"`
	Summary string    `json:"summary"` // human-readable one-line description
	Changes []Change  `json:"changes"`
	Undoes  int       `json:"undoes,omitempty"` // forward seq reversed, when Op == OpUndo
	Redoes  int       `json:"redoes,omitempty"` // forward seq re-applied, when Op == OpRedo
}

// Read returns the journal entries in the order they were recorded. A missing
// journal file is not an error: it yields no entries, the state of a repository
// that has recorded no operations yet (or one created before journaling
// existed), so kit undo degrades to "nothing to undo" rather than failing.
func Read(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var entries []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("journal: malformed entry: %w", err)
		}
		entries = append(entries, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

// Append records e at the end of the journal, assigning it the next sequence
// number, and returns the stored entry. The caller sets Op, Time, Summary,
// Changes, and (for an undo) Undoes; Append owns Seq so sequence numbers stay
// gap-free and monotonic.
func Append(path string, e Entry) (Entry, error) {
	existing, err := Read(path)
	if err != nil {
		return Entry{}, err
	}
	e.Seq = 1
	if n := len(existing); n > 0 {
		e.Seq = existing[n-1].Seq + 1
	}

	line, err := json.Marshal(e)
	if err != nil {
		return Entry{}, err
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return Entry{}, err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return Entry{}, err
	}
	if err := f.Close(); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// Undone returns the set of forward-operation sequence numbers whose effect is
// currently reversed: undone by a kit undo and not since re-applied by a kit redo.
//
// An undo names the forward seq it reversed in Undoes; a redo names the forward
// seq it re-applied in Redoes. Processing the log in recorded order, an undo adds
// its seq and a later redo removes it again, so a seq that has been undone and
// then redone (any number of times) reflects only its net state. Because undo
// only ever targets forward operations, the set contains forward seqs alone.
//
// This is the single source of truth that Target (which never re-targets an
// undone op), RedoTarget (which re-applies a still-undone op), and kit journal
// (which marks undone entries) all read, so they can never disagree.
func Undone(entries []Entry) map[int]bool {
	undone := make(map[int]bool)
	for _, e := range entries {
		switch e.Op {
		case OpUndo:
			undone[e.Undoes] = true
		case OpRedo:
			delete(undone, e.Redoes)
		}
	}
	return undone
}

// Target returns the operation a fresh kit undo would reverse: the most recent
// forward operation whose effect is still in place (not currently undone). It
// returns ok false when there is nothing left to undo.
//
// Reversals - both undos and redos - are never themselves undo targets. A second
// consecutive undo therefore reverses the previous commit (undo walks backward
// through history) rather than the undo itself. After a redo re-applies a forward
// operation, that operation is live again and becomes the target once more, so an
// undo following a redo simply re-undoes it through this same path.
func Target(entries []Entry) (Entry, bool) {
	undone := Undone(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Op == OpUndo || e.Op == OpRedo || undone[e.Seq] {
			continue
		}
		return e, true
	}
	return Entry{}, false
}

// RedoTarget returns the forward operation a fresh kit redo would re-apply: the
// one reversed by the most recent undo that is still in effect. It returns ok
// false when there is nothing to redo (no undo is currently in effect).
//
// Redoing therefore unwinds the undo stack last-in-first-out: after undoing two
// commits, the first redo re-applies the more recently undone one. The forward
// Entry is returned (found by its sequence number) so redo can re-apply its
// recorded Old->New ref changes.
func RedoTarget(entries []Entry) (Entry, bool) {
	undone := Undone(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Op != OpUndo || !undone[e.Undoes] {
			continue
		}
		if forward, ok := findBySeq(entries, e.Undoes); ok {
			return forward, true
		}
	}
	return Entry{}, false
}

// findBySeq returns the entry with the given sequence number. Sequence numbers
// are gap-free today, but a linear find survives any future change to how they
// are assigned, where indexing entries[seq-1] would silently corrupt.
func findBySeq(entries []Entry, seq int) (Entry, bool) {
	for _, e := range entries {
		if e.Seq == seq {
			return e, true
		}
	}
	return Entry{}, false
}
