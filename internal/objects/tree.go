package objects

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

// File modes recorded in a tree entry. kit keeps git's familiar octal modes so
// the format stays recognizable, but only distinguishes the three cases that
// affect a checkout: a regular file, an executable file, and a subdirectory.
const (
	ModeFile = "100644" // regular file
	ModeExec = "100755" // executable file
	ModeDir  = "40000"  // subdirectory (points at a tree)
)

// TreeEntry is one named child of a tree: either a file (a blob) or a
// subdirectory (another tree).
type TreeEntry struct {
	Mode string // one of ModeFile, ModeExec, ModeDir
	Kind Kind   // KindBlob or KindTree
	ID   string // object id of the referenced blob or tree
	Name string // entry name (a single path component, not a full path)
}

// EncodeTree serializes entries into the canonical byte form of a tree object.
//
// The encoding is deterministic: entries are sorted by name so that the same
// set of children always produces the same bytes, and therefore the same
// object id. Each entry is one line:
//
//	<mode> <kind> <id> <name>\n
//
// The name is the final field so it may contain spaces. Names may not contain a
// newline (that would break the line framing) or a slash (a name is a single
// path component, not a path); both are rejected. Duplicate names are rejected
// because a directory cannot hold two children with the same name.
func EncodeTree(entries []TreeEntry) ([]byte, error) {
	sorted := make([]TreeEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var buf bytes.Buffer
	var prev string
	for i, e := range sorted {
		if err := validateEntry(e); err != nil {
			return nil, err
		}
		if i > 0 && e.Name == prev {
			return nil, fmt.Errorf("tree: duplicate entry name %q", e.Name)
		}
		prev = e.Name
		fmt.Fprintf(&buf, "%s %s %s %s\n", e.Mode, e.Kind, e.ID, e.Name)
	}
	return buf.Bytes(), nil
}

func validateEntry(e TreeEntry) error {
	switch e.Kind {
	case KindBlob, KindTree:
	default:
		return fmt.Errorf("tree: entry %q has invalid kind %q", e.Name, e.Kind)
	}
	switch e.Mode {
	case ModeFile, ModeExec, ModeDir:
	default:
		return fmt.Errorf("tree: entry %q has invalid mode %q", e.Name, e.Mode)
	}
	if (e.Mode == ModeDir) != (e.Kind == KindTree) {
		return fmt.Errorf("tree: entry %q mode %q and kind %q disagree", e.Name, e.Mode, e.Kind)
	}
	if err := ValidateID(e.ID); err != nil {
		return fmt.Errorf("tree: entry %q: %w", e.Name, err)
	}
	if e.Name == "" {
		return fmt.Errorf("tree: entry has empty name")
	}
	if strings.ContainsAny(e.Name, "\n/") {
		return fmt.Errorf("tree: entry name %q contains a newline or slash", e.Name)
	}
	return nil
}

// DecodeTree parses the byte form produced by EncodeTree back into entries, in
// the order stored (i.e. sorted by name). It validates every field, so a
// successful decode guarantees well-formed entries.
func DecodeTree(content []byte) ([]TreeEntry, error) {
	if len(content) == 0 {
		return nil, nil
	}
	var entries []TreeEntry
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		fields := strings.SplitN(line, " ", 4)
		if len(fields) != 4 {
			return nil, fmt.Errorf("tree: malformed entry line %q", line)
		}
		e := TreeEntry{Mode: fields[0], Kind: Kind(fields[1]), ID: fields[2], Name: fields[3]}
		if err := validateEntry(e); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}
