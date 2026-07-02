package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/sig"
)

const logUsage = "kit log"

var logCmd = &Command{
	Name:    "log",
	Summary: "Show the commit history of the current branch",
	Usage:   logUsage,
	Run:     runLog,
}

// dateLayout renders a commit's timestamp in the author's own UTC offset.
const dateLayout = "Mon Jan 2 15:04:05 2006 -0700"

func runLog(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", logUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	store := objects.NewStore(l.ObjectsDir())

	id, err := repo.ResolveHead(l)
	if err != nil {
		if errors.Is(err, repo.ErrRefNotFound) {
			return errors.New("no commits yet")
		}
		return err
	}

	// Walk the history newest first, following the first parent. Merges (which
	// have more than one parent) are not created yet; first-parent is the
	// forward-compatible choice for a linear log.
	for id != "" {
		c, err := readCommit(store, id)
		if err != nil {
			return err
		}
		if err := writeLogEntry(env, id, c); err != nil {
			return err
		}
		if len(c.Parents) == 0 {
			break
		}
		id = c.Parents[0]
	}
	return nil
}

// writeLogEntry prints one commit in kit's log format:
//
//	commit <id>
//	Author: Name <email>
//	Date:   Tue Nov 14 22:13:20 2023 +0000
//
//	    <message, indented>
func writeLogEntry(env *Env, id string, c objects.Commit) error {
	author, err := sig.Parse(c.Author)
	if err != nil {
		return fmt.Errorf("commit %s: %w", id, err)
	}

	fmt.Fprintf(env.Stdout, "commit %s\n", id)
	fmt.Fprintf(env.Stdout, "Author: %s <%s>\n", author.Name, author.Email)
	fmt.Fprintf(env.Stdout, "Date:   %s\n\n", author.When.Format(dateLayout))

	// Trim trailing newlines so a message that ends in "\n" does not emit a
	// dangling blank, indented line. Blank lines within the body are printed
	// truly empty rather than as four trailing spaces.
	for _, line := range strings.Split(strings.TrimRight(c.Message, "\n"), "\n") {
		if line == "" {
			fmt.Fprintln(env.Stdout)
			continue
		}
		fmt.Fprintf(env.Stdout, "    %s\n", line)
	}
	fmt.Fprintln(env.Stdout)
	return nil
}
