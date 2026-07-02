package merge

import (
	"bytes"
	"strings"
)

// SplitLines breaks content into physical lines, each retaining its own trailing
// newline. A final line without a newline is kept verbatim, so the returned
// tokens concatenate back to exactly content.
//
// This is the single line tokenization every kit component that reconciles or
// diffs file content shares: it is Merge3's input contract, the input kit diff
// feeds its differ, and what the tree-level merge tokenizes with. Because a line
// is a merge/diff unit exactly when its bytes are identical, keeping one owner
// of the rule keeps all of them consistent with each other and with blob ids -
// a newline-only change is a real change everywhere, never "modified" in one
// view and unchanged in another.
func SplitLines(content []byte) []string {
	s := string(content)
	if s == "" {
		return nil
	}
	var lines []string
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return append(lines, s)
		}
		lines = append(lines, s[:i+1])
		s = s[i+1:]
		if s == "" {
			return lines
		}
	}
}

// IsBinary reports whether content should be treated as binary and therefore
// never fed to a line-level merge or diff: the presence of a NUL byte is the
// cheap, reliable heuristic diff tools use.
//
// Merge3 must not be applied to binary content - its markers and line-by-line
// reconciliation are meaningless there - so the tree-level merge calls this to
// route a file both sides changed to a whole-file conflict instead of a line
// merge when either version is binary.
func IsBinary(content []byte) bool {
	return bytes.IndexByte(content, 0) >= 0
}
