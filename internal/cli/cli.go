// Package cli implements kit's command-line surface.
//
// Commands are plain values registered in a single table, so adding one is a
// matter of appending to the registry - there is no hidden dispatch magic. The
// process I/O and working directory are threaded through an Env value, which
// keeps every command deterministic and testable without touching real stdio.
package cli

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"
)

// Version is the kit release identifier.
const Version = "0.1.0"

// Env carries the ambient process state a command needs. Injecting it (rather
// than reaching for os.Stdout / os.Getwd / time.Now directly) makes commands
// deterministic and testable.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	Wd     string // working directory commands resolve relative paths against

	// Now and Getenv are the clock and environment a command reads. They are
	// injected so a commit's timestamp and author are reproducible under test.
	// Both may be left nil; the accessors below fall back to the real process
	// clock and environment, so no construction site is obligated to set them.
	Now    func() time.Time
	Getenv func(string) string
}

// now returns the current time, defaulting to the real clock when unset.
func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// getenv reads an environment variable, defaulting to the real environment
// when unset.
func (e *Env) getenv(key string) string {
	if e.Getenv != nil {
		return e.Getenv(key)
	}
	return os.Getenv(key)
}

// Command is a single kit subcommand.
type Command struct {
	Name    string
	Summary string // one-line description shown in help
	Usage   string // usage synopsis
	Run     func(env *Env, args []string) error
}

// registry lists every available command in display order.
var registry = []*Command{
	initCmd,
	statusCmd,
	diffCmd,
	commitCmd,
	logCmd,
	branchCmd,
	switchCmd,
	mergeCmd,
	journalCmd,
	undoCmd,
	redoCmd,
	hashObjectCmd,
	catObjectCmd,
}

// Main is the real process entry point. It returns an exit code.
func Main(args []string) int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "kit:", err)
		return 1
	}
	env := &Env{Stdout: os.Stdout, Stderr: os.Stderr, Wd: wd, Now: time.Now, Getenv: os.Getenv}
	return Dispatch(env, args)
}

// Dispatch routes args to a command using env for I/O. It is separated from
// Main so tests can drive it with in-memory buffers and a temp directory.
func Dispatch(env *Env, args []string) int {
	if len(args) == 0 {
		printUsage(env.Stdout)
		return 0
	}

	switch args[0] {
	case "help", "-h", "--help":
		printUsage(env.Stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintf(env.Stdout, "kit %s\n", Version)
		return 0
	}

	for _, c := range registry {
		if c.Name == args[0] {
			if err := c.Run(env, args[1:]); err != nil {
				fmt.Fprintf(env.Stderr, "kit %s: %v\n", c.Name, err)
				return 1
			}
			return 0
		}
	}

	fmt.Fprintf(env.Stderr, "kit: unknown command %q\nRun 'kit help' to see available commands.\n", args[0])
	return 1
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, "kit - a friendlier, safer version control system\n\n")
	fmt.Fprint(w, "Usage:\n  kit <command> [arguments]\n\nCommands:\n")

	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	for _, c := range registry {
		fmt.Fprintf(tw, "  %s\t%s\n", c.Name, c.Summary)
	}
	fmt.Fprintf(tw, "  %s\t%s\n", "help", "Show this help")
	fmt.Fprintf(tw, "  %s\t%s\n", "version", "Print the kit version")
	tw.Flush()

	fmt.Fprint(w, "\nRun 'kit <command>' with no arguments to see its usage.\n")
}
