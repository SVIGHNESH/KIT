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
	OpUndo         = "undo"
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
	Undoes  int       `json:"undoes,omitempty"` // seq reversed, when Op == OpUndo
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

// Undone returns the set of sequence numbers that have been reversed by an undo.
// An undo entry names the sequence it reversed in Undoes, so a seq is undone
// exactly when some OpUndo entry points at it. This is the single source of truth
// both Target (which never re-targets an undone op) and kit journal (which marks
// undone entries) read, so the two can never disagree about what has been undone.
func Undone(entries []Entry) map[int]bool {
	undone := make(map[int]bool)
	for _, e := range entries {
		if e.Op == OpUndo {
			undone[e.Undoes] = true
		}
	}
	return undone
}

// Target returns the operation a fresh kit undo would reverse: the most recent
// forward operation that has not already been undone. It returns ok false when
// there is nothing left to undo.
//
// A second consecutive undo therefore reverses the previous commit (undo walks
// backward through history), not the undo itself: undo records are never
// targets. Reversing an undo (redo) is deliberately out of scope for now.
func Target(entries []Entry) (Entry, bool) {
	undone := Undone(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Op == OpUndo || undone[e.Seq] {
			continue
		}
		return e, true
	}
	return Entry{}, false
}
