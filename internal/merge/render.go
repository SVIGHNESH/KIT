package merge

import "strings"

// Conflict marker prefixes, matching git's familiar format so the markers are
// instantly recognizable and editor tooling that understands git conflicts
// works unchanged. The opening and closing markers are followed by a label
// (which branch the section came from); the separator stands alone.
const (
	markerOurs   = "<<<<<<< "
	markerSep    = "======="
	markerTheirs = ">>>>>>> "
)

// Render flattens the merged result into physical lines that concatenate back
// to the file's bytes. Clean chunks contribute their merged lines verbatim; a
// conflicting chunk is wrapped in git-style markers labelled with oursLabel and
// theirsLabel, so a human can find and resolve it:
//
//	<<<<<<< oursLabel
//	...our version...
//	=======
//	...their version...
//	>>>>>>> theirsLabel
//
// Each marker occupies its own line. If a section's last line lacks a trailing
// newline (a file with no final newline), a newline is inserted before the next
// marker so the marker is never glued onto real content - the same accommodation
// git makes.
func (r Result) Render(oursLabel, theirsLabel string) []string {
	var out []string
	emit := func(lines []string) { out = append(out, lines...) }

	// marker appends a marker line, first making sure the preceding line ended
	// with a newline so the marker stands alone.
	marker := func(text string) {
		if n := len(out); n > 0 && !strings.HasSuffix(out[n-1], "\n") {
			out[n-1] += "\n"
		}
		out = append(out, text+"\n")
	}

	for _, c := range r.Chunks {
		if !c.Conflict {
			emit(c.Lines)
			continue
		}
		marker(markerOurs + oursLabel)
		emit(c.Ours)
		marker(markerSep)
		emit(c.Theirs)
		marker(markerTheirs + theirsLabel)
	}
	return out
}
