package objects

import (
	"reflect"
	"strings"
	"testing"
)

// sampleEntries returns a fixed set of entries in a deliberately unsorted order,
// so tests can prove that encoding imposes a canonical (name-sorted) order.
func sampleEntries() []TreeEntry {
	return []TreeEntry{
		{Mode: ModeExec, Kind: KindBlob, ID: idOf("z"), Name: "run.sh"},
		{Mode: ModeFile, Kind: KindBlob, ID: idOf("a"), Name: "README.md"},
		{Mode: ModeDir, Kind: KindTree, ID: idOf("d"), Name: "src"},
	}
}

func idOf(s string) string { return ID(KindBlob, []byte(s)) }

func TestTreeRoundTrip(t *testing.T) {
	encoded, err := EncodeTree(sampleEntries())
	if err != nil {
		t.Fatalf("EncodeTree: %v", err)
	}
	decoded, err := DecodeTree(encoded)
	if err != nil {
		t.Fatalf("DecodeTree: %v", err)
	}

	// The decode is expected to come back sorted by name, matching what encode
	// stored.
	want := []string{"README.md", "run.sh", "src"}
	var got []string
	for _, e := range decoded {
		got = append(got, e.Name)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entry order = %v, want %v", got, want)
	}

	// Re-encoding the decoded entries must reproduce the exact same bytes.
	reencoded, err := EncodeTree(decoded)
	if err != nil {
		t.Fatalf("re-EncodeTree: %v", err)
	}
	if string(reencoded) != string(encoded) {
		t.Errorf("round-trip is not byte-stable")
	}
}

// TestTreeEncodingIsStable pins the exact object id of a known tree so the
// on-disk format cannot drift silently. Objects are immutable and
// content-addressed; if this id ever changes, existing repositories break.
func TestTreeEncodingIsStable(t *testing.T) {
	encoded, err := EncodeTree(sampleEntries())
	if err != nil {
		t.Fatalf("EncodeTree: %v", err)
	}
	const wantID = "b60673190bf0b253794791895579b9d9d07ee0b821225cc8f9344b753c0bc7e8"
	if got := ID(KindTree, encoded); got != wantID {
		t.Errorf("tree id = %s, want %s\nencoded:\n%s", got, wantID, encoded)
	}
}

func TestTreeEmpty(t *testing.T) {
	encoded, err := EncodeTree(nil)
	if err != nil {
		t.Fatalf("EncodeTree(nil): %v", err)
	}
	if len(encoded) != 0 {
		t.Errorf("empty tree encoded to %q, want empty", encoded)
	}
	decoded, err := DecodeTree(encoded)
	if err != nil {
		t.Fatalf("DecodeTree: %v", err)
	}
	if len(decoded) != 0 {
		t.Errorf("empty tree decoded to %d entries, want 0", len(decoded))
	}
}

func TestTreeNameWithSpaces(t *testing.T) {
	entries := []TreeEntry{{Mode: ModeFile, Kind: KindBlob, ID: idOf("x"), Name: "my notes.txt"}}
	encoded, err := EncodeTree(entries)
	if err != nil {
		t.Fatalf("EncodeTree: %v", err)
	}
	decoded, err := DecodeTree(encoded)
	if err != nil {
		t.Fatalf("DecodeTree: %v", err)
	}
	if len(decoded) != 1 || decoded[0].Name != "my notes.txt" {
		t.Fatalf("name with spaces did not survive: %+v", decoded)
	}
}

func TestTreeRejectsBadEntries(t *testing.T) {
	good := idOf("ok")
	cases := map[string]TreeEntry{
		"empty name":         {Mode: ModeFile, Kind: KindBlob, ID: good, Name: ""},
		"newline in name":    {Mode: ModeFile, Kind: KindBlob, ID: good, Name: "a\nb"},
		"slash in name":      {Mode: ModeFile, Kind: KindBlob, ID: good, Name: "a/b"},
		"bad id":             {Mode: ModeFile, Kind: KindBlob, ID: "nothex", Name: "f"},
		"bad kind":           {Mode: ModeFile, Kind: "widget", ID: good, Name: "f"},
		"bad mode":           {Mode: "777", Kind: KindBlob, ID: good, Name: "f"},
		"mode/kind mismatch": {Mode: ModeDir, Kind: KindBlob, ID: good, Name: "f"},
	}
	for name, e := range cases {
		if _, err := EncodeTree([]TreeEntry{e}); err == nil {
			t.Errorf("%s: EncodeTree succeeded, want error", name)
		}
	}
}

func TestTreeRejectsDuplicateNames(t *testing.T) {
	dup := []TreeEntry{
		{Mode: ModeFile, Kind: KindBlob, ID: idOf("1"), Name: "same"},
		{Mode: ModeFile, Kind: KindBlob, ID: idOf("2"), Name: "same"},
	}
	if _, err := EncodeTree(dup); err == nil {
		t.Error("EncodeTree accepted duplicate names, want error")
	}
}

func TestDecodeTreeRejectsMalformed(t *testing.T) {
	for _, bad := range []string{
		"garbage\n",
		"100644 blob\n",               // too few fields
		"100644 blob deadbeef file\n", // id too short
	} {
		if _, err := DecodeTree([]byte(bad)); err == nil {
			t.Errorf("DecodeTree(%q) succeeded, want error", bad)
		}
	}
}

func TestDecodeTreeIgnoresTrailingContent(t *testing.T) {
	// A single well-formed line without a trailing newline must still parse.
	line := "100644 blob " + idOf("y") + " f.txt"
	if _, err := DecodeTree([]byte(line)); err != nil {
		t.Errorf("DecodeTree without trailing newline failed: %v", err)
	}
	if strings.Count(line, "\n") != 0 {
		t.Fatal("test setup: line should have no newline")
	}
}
