// Command kit is a friendlier, safer version control system.
//
// kit is a from-scratch VCS that keeps the proven parts of git's design
// (content-addressable storage, immutable history) while removing the rough
// edges that trip developers up: the confusing staging area, an inconsistent
// command surface, and undo operations that are dangerous and hard to find.
//
// See docs/DESIGN.md for the full rationale.
package main

import (
	"os"

	"github.com/openencrypt/kit/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
