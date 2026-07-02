// Package sig defines kit's identity-and-time signature: the "who and when"
// stamped onto a commit as its author and committer.
//
// A signature is stored inside a commit as a single opaque line so the object
// codec stays free of identity and clock concerns (see internal/objects). This
// package owns that line's exact format in one place: the porcelain that writes
// a commit formats a signature here, and the porcelain that reads history back
// (kit log) parses it here, so the two can never drift apart.
package sig

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Signature identifies a person and the instant they acted. When preserves the
// original UTC offset, so history can be shown in the author's own local time
// rather than being flattened to UTC.
type Signature struct {
	Name  string
	Email string
	When  time.Time
}

// Format renders a signature into kit's canonical single-line form:
//
//	Name <email> <unix-seconds> <±hhmm>
//
// This is the exact string stored in a commit's author and committer fields.
func (s Signature) Format() string {
	return fmt.Sprintf("%s <%s> %d %s", s.Name, s.Email, s.When.Unix(), s.When.Format("-0700"))
}

// Parse reads a signature back from the canonical form produced by Format.
//
// It scans right to left - timezone, then unix seconds, then the <email> group -
// because a person's name may itself contain spaces, '<', or '>', which a naive
// left-to-right split would misattribute. The email is taken to be the final
// <...> group, and the name is everything before it.
func Parse(s string) (Signature, error) {
	rest, tz, ok := cutLast(s, ' ')
	if !ok {
		return Signature{}, fmt.Errorf("signature %q: missing timezone", s)
	}
	rest, unixField, ok := cutLast(rest, ' ')
	if !ok {
		return Signature{}, fmt.Errorf("signature %q: missing timestamp", s)
	}

	secs, err := strconv.ParseInt(unixField, 10, 64)
	if err != nil {
		return Signature{}, fmt.Errorf("signature %q: bad timestamp: %w", s, err)
	}
	offset, err := parseOffset(tz)
	if err != nil {
		return Signature{}, fmt.Errorf("signature %q: %w", s, err)
	}

	// rest is now "Name <email>"; the email is the final <...> group, which must
	// close at the very end of the string.
	openIdx := strings.LastIndexByte(rest, '<')
	closeIdx := strings.LastIndexByte(rest, '>')
	if openIdx < 0 || closeIdx != len(rest)-1 || closeIdx < openIdx {
		return Signature{}, fmt.Errorf("signature %q: missing <email>", s)
	}
	email := rest[openIdx+1 : closeIdx]
	name := strings.TrimSpace(rest[:openIdx])
	if name == "" {
		return Signature{}, fmt.Errorf("signature %q: missing name", s)
	}

	loc := time.FixedZone(tz, offset)
	return Signature{
		Name:  name,
		Email: email,
		When:  time.Unix(secs, 0).In(loc),
	}, nil
}

// cutLast splits s around the last occurrence of sep, returning the text before
// and after it. found is false when sep is absent.
func cutLast(s string, sep byte) (before, after string, found bool) {
	i := strings.LastIndexByte(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// parseOffset converts a "±hhmm" timezone field into seconds east of UTC.
func parseOffset(tz string) (int, error) {
	if len(tz) != 5 || (tz[0] != '+' && tz[0] != '-') {
		return 0, fmt.Errorf("bad timezone %q", tz)
	}
	h, herr := strconv.Atoi(tz[1:3])
	m, merr := strconv.Atoi(tz[3:5])
	if herr != nil || merr != nil {
		return 0, fmt.Errorf("bad timezone %q", tz)
	}
	off := (h*60 + m) * 60
	if tz[0] == '-' {
		off = -off
	}
	return off, nil
}
