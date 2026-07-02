package journal

import (
	"path/filepath"
	"testing"
	"time"
)

// commit builds a forward commit entry for a ref moving old -> new.
func commit(seq int, ref, old, new string) Entry {
	return Entry{Seq: seq, Op: OpCommit, Changes: []Change{{Ref: ref, Old: old, New: new}}}
}

// undo builds an undo entry reversing the operation with sequence number seq.
func undo(seq, undoes int) Entry {
	return Entry{Seq: seq, Op: OpUndo, Undoes: undoes}
}

// redo builds a redo entry re-applying the forward operation with sequence
// number redoes.
func redo(seq, redoes int) Entry {
	return Entry{Seq: seq, Op: OpRedo, Redoes: redoes}
}

// TestTarget pins the backward-walk-with-undone-set that decides what a fresh
// undo reverses - the bug-prone core of the whole feature.
func TestTarget(t *testing.T) {
	const ref = "refs/heads/main"
	cases := []struct {
		name    string
		entries []Entry
		wantSeq int // 0 means "expect ok == false"
		wantOK  bool
	}{
		{
			name:   "empty journal has nothing to undo",
			wantOK: false,
		},
		{
			name:    "single commit is the target",
			entries: []Entry{commit(1, ref, "", "A")},
			wantSeq: 1, wantOK: true,
		},
		{
			name:    "two commits target the newest",
			entries: []Entry{commit(1, ref, "", "A"), commit(2, ref, "A", "B")},
			wantSeq: 2, wantOK: true,
		},
		{
			name:    "after undoing the newest, target the previous commit",
			entries: []Entry{commit(1, ref, "", "A"), commit(2, ref, "A", "B"), undo(3, 2)},
			wantSeq: 1, wantOK: true,
		},
		{
			name:    "after undoing down to unborn, nothing remains",
			entries: []Entry{commit(1, ref, "", "A"), commit(2, ref, "A", "B"), undo(3, 2), undo(4, 1)},
			wantOK:  false,
		},
		{
			name:    "undo then a new commit targets that new commit",
			entries: []Entry{commit(1, ref, "", "A"), undo(2, 1), commit(3, ref, "", "C")},
			wantSeq: 3, wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Target(tc.entries)
			if ok != tc.wantOK {
				t.Fatalf("Target ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && got.Seq != tc.wantSeq {
				t.Errorf("Target seq = %d, want %d", got.Seq, tc.wantSeq)
			}
		})
	}
}

// TestUndoneMatchesTarget verifies the two functions kit journal and kit undo
// share stay consistent: the entry Target picks is never one Undone reports as
// reversed, and Undone holds exactly the seqs the undo entries name. Because both
// read the same Undone set, the journal's "undone" labels and its "next undo"
// marker can never contradict what undo actually does.
func TestUndoneMatchesTarget(t *testing.T) {
	const ref = "refs/heads/main"
	entries := []Entry{
		commit(1, ref, "", "A"),
		commit(2, ref, "A", "B"),
		undo(3, 2),
		commit(4, ref, "A", "C"),
	}

	undone := Undone(entries)
	if len(undone) != 1 || !undone[2] {
		t.Fatalf("Undone = %v, want {2}", undone)
	}

	target, ok := Target(entries)
	if !ok {
		t.Fatal("expected a target")
	}
	if target.Seq != 4 {
		t.Errorf("Target seq = %d, want 4 (newest not-undone)", target.Seq)
	}
	if undone[target.Seq] {
		t.Errorf("Target seq %d is also reported undone; the two must never overlap", target.Seq)
	}
}

// TestUndoneNetsRedoAgainstUndo is the direct guard on the add/delete ordering
// in Undone: a forward op that is undone and then redone must not count as
// undone, while one undone twice with a single redo between must.
func TestUndoneNetsRedoAgainstUndo(t *testing.T) {
	const ref = "refs/heads/main"

	// commit A, undo it, redo it: A is live again, so nothing is undone.
	undoneThenRedone := Undone([]Entry{commit(1, ref, "", "A"), undo(2, 1), redo(3, 1)})
	if len(undoneThenRedone) != 0 {
		t.Errorf("undo-then-redo Undone = %v, want empty (net not undone)", undoneThenRedone)
	}

	// commit A, undo, redo, undo again: A ends undone.
	undoneAgain := Undone([]Entry{commit(1, ref, "", "A"), undo(2, 1), redo(3, 1), undo(4, 1)})
	if len(undoneAgain) != 1 || !undoneAgain[1] {
		t.Errorf("undo-redo-undo Undone = %v, want {1}", undoneAgain)
	}
}

// TestTargetSkipsRedo verifies a redo makes its forward operation the undo target
// again (redos are never targets themselves), so an undo following a redo
// re-undoes the operation through the ordinary backward walk.
func TestTargetSkipsRedo(t *testing.T) {
	const ref = "refs/heads/main"
	entries := []Entry{commit(1, ref, "", "A"), undo(2, 1), redo(3, 1)}

	target, ok := Target(entries)
	if !ok {
		t.Fatal("expected a target after a redo")
	}
	if target.Seq != 1 {
		t.Errorf("Target seq = %d, want 1 (the re-applied forward op, not the redo entry)", target.Seq)
	}
}

// TestRedoTargetLIFO pins that redo unwinds the undo stack last-in-first-out and
// returns the forward entry (so its Old->New changes are available), reporting
// nothing to redo once every undo has been re-applied.
func TestRedoTargetLIFO(t *testing.T) {
	const ref = "refs/heads/main"

	if _, ok := RedoTarget([]Entry{commit(1, ref, "", "A")}); ok {
		t.Error("RedoTarget with no undo in effect should report nothing to redo")
	}

	// Two commits undone in reverse order: the first redo re-applies the most
	// recently undone one (A), then the next re-applies B.
	base := []Entry{commit(1, ref, "", "A"), commit(2, ref, "A", "B"), undo(3, 2), undo(4, 1)}
	first, ok := RedoTarget(base)
	if !ok || first.Seq != 1 {
		t.Fatalf("first RedoTarget seq = %d ok = %v, want 1 (A, last undone)", first.Seq, ok)
	}
	if len(first.Changes) != 1 || first.Changes[0].New != "A" {
		t.Errorf("RedoTarget returned changes %+v, want the forward op's Old->New for A", first.Changes)
	}

	afterFirstRedo := append(append([]Entry(nil), base...), redo(5, 1))
	second, ok := RedoTarget(afterFirstRedo)
	if !ok || second.Seq != 2 {
		t.Fatalf("second RedoTarget seq = %d ok = %v, want 2 (B)", second.Seq, ok)
	}

	afterSecondRedo := append(append([]Entry(nil), afterFirstRedo...), redo(6, 2))
	if _, ok := RedoTarget(afterSecondRedo); ok {
		t.Error("RedoTarget after redoing everything should report nothing to redo")
	}
}

// TestReadMissingIsEmpty verifies that an absent journal is not an error - it is
// the state of a repository that has recorded no operations yet.
func TestReadMissingIsEmpty(t *testing.T) {
	entries, err := Read(filepath.Join(t.TempDir(), "journal"))
	if err != nil {
		t.Fatalf("Read of missing journal: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("entries = %v, want empty", entries)
	}
}

// TestAppendReadRoundTrip verifies that Append assigns gap-free sequence numbers
// and that Read reconstructs entries (including their times) in order.
func TestAppendReadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	when := time.Unix(1700000000, 0).UTC()

	first, err := Append(path, Entry{Op: OpCommit, Time: when, Summary: "first", Changes: []Change{{Ref: "refs/heads/main", New: "A"}}})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", first.Seq)
	}

	second, err := Append(path, Entry{Op: OpUndo, Time: when, Summary: "undo first", Undoes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Seq != 2 {
		t.Fatalf("second seq = %d, want 2", second.Seq)
	}

	entries, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("read %d entries, want 2", len(entries))
	}
	if entries[0].Summary != "first" || entries[1].Undoes != 1 {
		t.Errorf("round trip mismatch: %+v", entries)
	}
	if !entries[0].Time.Equal(when) {
		t.Errorf("time round trip = %v, want %v", entries[0].Time, when)
	}
}
