package objects

import (
	"reflect"
	"testing"
)

func sampleCommit() Commit {
	return Commit{
		Tree:      idOf("tree-stand-in"),
		Parents:   []string{idOf("parent")},
		Author:    "Ada Lovelace <ada@example.com> 1700000000 +0000",
		Committer: "Ada Lovelace <ada@example.com> 1700000000 +0000",
		Message:   "first real commit\n",
	}
}

func TestCommitRoundTrip(t *testing.T) {
	want := sampleCommit()
	encoded, err := EncodeCommit(want)
	if err != nil {
		t.Fatalf("EncodeCommit: %v", err)
	}
	got, err := DecodeCommit(encoded)
	if err != nil {
		t.Fatalf("DecodeCommit: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", got, want)
	}
}

func TestCommitInitialHasNoParents(t *testing.T) {
	c := sampleCommit()
	c.Parents = nil
	encoded, err := EncodeCommit(c)
	if err != nil {
		t.Fatalf("EncodeCommit: %v", err)
	}
	got, err := DecodeCommit(encoded)
	if err != nil {
		t.Fatalf("DecodeCommit: %v", err)
	}
	if len(got.Parents) != 0 {
		t.Errorf("initial commit has %d parents, want 0", len(got.Parents))
	}
}

func TestCommitMergeHasManyParents(t *testing.T) {
	c := sampleCommit()
	c.Parents = []string{idOf("p1"), idOf("p2"), idOf("p3")}
	encoded, err := EncodeCommit(c)
	if err != nil {
		t.Fatalf("EncodeCommit: %v", err)
	}
	got, err := DecodeCommit(encoded)
	if err != nil {
		t.Fatalf("DecodeCommit: %v", err)
	}
	if !reflect.DeepEqual(got.Parents, c.Parents) {
		t.Errorf("parents = %v, want %v", got.Parents, c.Parents)
	}
}

func TestCommitMultilineMessage(t *testing.T) {
	c := sampleCommit()
	c.Message = "subject line\n\nA body paragraph.\n\nAnother paragraph.\n"
	encoded, err := EncodeCommit(c)
	if err != nil {
		t.Fatalf("EncodeCommit: %v", err)
	}
	got, err := DecodeCommit(encoded)
	if err != nil {
		t.Fatalf("DecodeCommit: %v", err)
	}
	if got.Message != c.Message {
		t.Errorf("message = %q, want %q", got.Message, c.Message)
	}
}

// TestCommitEncodingIsStable pins the object id of a known commit so the format
// cannot drift silently.
func TestCommitEncodingIsStable(t *testing.T) {
	// Build the same commit the pinning tool used: its tree is the stable tree
	// from the tree tests, and its single parent is the blob id of "p".
	c := Commit{
		Tree:      "b60673190bf0b253794791895579b9d9d07ee0b821225cc8f9344b753c0bc7e8",
		Parents:   []string{idOf("p")},
		Author:    "Ada Lovelace <ada@example.com> 1700000000 +0000",
		Committer: "Ada Lovelace <ada@example.com> 1700000000 +0000",
		Message:   "first real commit\n",
	}
	encoded, err := EncodeCommit(c)
	if err != nil {
		t.Fatalf("EncodeCommit: %v", err)
	}
	const wantID = "984166ec7405b6e850fdf4917024817d1062ce7a9cad770ccafb2fc615e99051"
	if got := ID(KindCommit, encoded); got != wantID {
		t.Errorf("commit id = %s, want %s\nencoded:\n%s", got, wantID, encoded)
	}
}

func TestEncodeCommitRejectsBadFields(t *testing.T) {
	base := sampleCommit()
	mutate := map[string]func(*Commit){
		"bad tree":          func(c *Commit) { c.Tree = "nothex" },
		"bad parent":        func(c *Commit) { c.Parents = []string{"nothex"} },
		"empty author":      func(c *Commit) { c.Author = "" },
		"empty committer":   func(c *Commit) { c.Committer = "" },
		"newline in author": func(c *Commit) { c.Author = "Ada\n<ada@x>" },
	}
	for name, m := range mutate {
		c := base
		m(&c)
		if _, err := EncodeCommit(c); err == nil {
			t.Errorf("%s: EncodeCommit succeeded, want error", name)
		}
	}
}

func TestDecodeCommitRejectsMalformed(t *testing.T) {
	for _, bad := range []string{
		"tree " + idOf("t") + "\nauthor a\ncommitter c", // no blank line before message
		"author a\ncommitter c\n\nmsg",                  // missing tree
		"tree " + idOf("t") + "\ncommitter c\n\nmsg",    // missing author
		"tree " + idOf("t") + "\nauthor a\n\nmsg",       // missing committer
		"tree nothex\nauthor a\ncommitter c\n\nmsg",     // invalid tree id
		"nonsense\nauthor a\ncommitter c\n\nmsg",        // header with no space
		"weird value\ntree " + idOf("t") + "\n\nmsg",    // unknown header key
	} {
		if _, err := DecodeCommit([]byte(bad)); err == nil {
			t.Errorf("DecodeCommit(%q) succeeded, want error", bad)
		}
	}
}
