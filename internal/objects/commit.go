package objects

import (
	"bytes"
	"fmt"
	"strings"
)

// Commit is a snapshot of a tree together with the history metadata that links
// snapshots into a graph.
//
// Author and Committer are pre-formatted signature lines (for example
// "Ada Lovelace <ada@example.com> 1700000000 +0000"). Keeping them as opaque
// strings keeps this codec free of identity and clock concerns; the porcelain
// that creates commits is responsible for formatting a signature.
type Commit struct {
	Tree      string   // object id of the snapshotted tree
	Parents   []string // parent commit ids: 0 for the first commit, 1 normally, n for a merge
	Author    string   // who wrote the change
	Committer string   // who recorded it
	Message   string   // free-form description; may span multiple lines
}

// EncodeCommit serializes a commit into its canonical byte form:
//
//	tree <id>\n
//	parent <id>\n      (repeated once per parent, in order)
//	author <signature>\n
//	committer <signature>\n
//	\n
//	<message>
//
// The header ids and single-line signatures are validated, so a commit that
// encodes successfully is guaranteed to round-trip.
func EncodeCommit(c Commit) ([]byte, error) {
	if err := ValidateID(c.Tree); err != nil {
		return nil, fmt.Errorf("commit: tree: %w", err)
	}
	for _, p := range c.Parents {
		if err := ValidateID(p); err != nil {
			return nil, fmt.Errorf("commit: parent: %w", err)
		}
	}
	if err := validateSignature("author", c.Author); err != nil {
		return nil, err
	}
	if err := validateSignature("committer", c.Committer); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "tree %s\n", c.Tree)
	for _, p := range c.Parents {
		fmt.Fprintf(&buf, "parent %s\n", p)
	}
	fmt.Fprintf(&buf, "author %s\n", c.Author)
	fmt.Fprintf(&buf, "committer %s\n", c.Committer)
	buf.WriteByte('\n')
	buf.WriteString(c.Message)
	return buf.Bytes(), nil
}

func validateSignature(field, sig string) error {
	if sig == "" {
		return fmt.Errorf("commit: %s is empty", field)
	}
	if strings.ContainsRune(sig, '\n') {
		return fmt.Errorf("commit: %s contains a newline", field)
	}
	return nil
}

// DecodeCommit parses the byte form produced by EncodeCommit. It requires the
// tree, author, and committer fields and validates every id.
func DecodeCommit(content []byte) (Commit, error) {
	header, message, found := strings.Cut(string(content), "\n\n")
	if !found {
		return Commit{}, fmt.Errorf("commit: missing blank line before message")
	}

	var c Commit
	c.Message = message
	var haveTree, haveAuthor, haveCommitter bool

	for _, line := range strings.Split(header, "\n") {
		key, val, ok := strings.Cut(line, " ")
		if !ok {
			return Commit{}, fmt.Errorf("commit: malformed header line %q", line)
		}
		switch key {
		case "tree":
			if err := ValidateID(val); err != nil {
				return Commit{}, fmt.Errorf("commit: tree: %w", err)
			}
			c.Tree, haveTree = val, true
		case "parent":
			if err := ValidateID(val); err != nil {
				return Commit{}, fmt.Errorf("commit: parent: %w", err)
			}
			c.Parents = append(c.Parents, val)
		case "author":
			c.Author, haveAuthor = val, true
		case "committer":
			c.Committer, haveCommitter = val, true
		default:
			return Commit{}, fmt.Errorf("commit: unknown header %q", key)
		}
	}

	if !haveTree {
		return Commit{}, fmt.Errorf("commit: missing tree")
	}
	if !haveAuthor {
		return Commit{}, fmt.Errorf("commit: missing author")
	}
	if !haveCommitter {
		return Commit{}, fmt.Errorf("commit: missing committer")
	}
	return c, nil
}
