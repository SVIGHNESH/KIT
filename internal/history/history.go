// Package history walks kit's commit graph.
//
// A commit records its parents, so the commits form a directed acyclic graph
// rooted at the initial commit. These traversals answer the ancestry questions
// the porcelain needs - today, whether one branch tip is reachable from another,
// which is what tells kit merge a fast-forward is possible.
package history

import (
	"fmt"

	"github.com/openencrypt/kit/internal/objects"
)

// IsAncestor reports whether ancestor is reachable from descendant by following
// parent links - that is, whether descendant's history contains ancestor. A
// commit is its own ancestor, so IsAncestor(x, x) is true.
//
// The walk follows every parent of every commit (not only the first) and uses a
// visited set, so it is correct - and terminates - once merge commits give a
// commit more than one parent and the graph stops being a simple chain. It reads
// commit objects from the store only to discover their parents.
func IsAncestor(store *objects.Store, ancestor, descendant string) (bool, error) {
	if err := objects.ValidateID(ancestor); err != nil {
		return false, fmt.Errorf("history: ancestor: %w", err)
	}

	visited := make(map[string]bool)
	stack := []string{descendant}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == ancestor {
			return true, nil
		}
		if visited[id] {
			continue
		}
		visited[id] = true

		c, err := readCommit(store, id)
		if err != nil {
			return false, err
		}
		stack = append(stack, c.Parents...)
	}
	return false, nil
}

// readCommit reads and decodes a commit object by id. It mirrors the cli helper
// of the same name, kept here so the graph walk owns no dependency on the cli
// package.
func readCommit(store *objects.Store, id string) (objects.Commit, error) {
	kind, content, err := store.Read(id)
	if err != nil {
		return objects.Commit{}, err
	}
	if kind != objects.KindCommit {
		return objects.Commit{}, fmt.Errorf("object %s is a %s, not a commit", id, kind)
	}
	return objects.DecodeCommit(content)
}
