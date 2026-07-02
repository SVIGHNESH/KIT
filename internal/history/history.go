// Package history walks kit's commit graph.
//
// A commit records its parents, so the commits form a directed acyclic graph
// rooted at the initial commit. These traversals answer the ancestry questions
// the porcelain needs: whether one branch tip is reachable from another
// (IsAncestor, which tells kit merge a fast-forward is possible), and the best
// common ancestor of two tips (MergeBase, the starting point a three-way merge
// of two diverged branches reconciles against).
package history

import (
	"fmt"
	"sort"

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

// MergeBase returns the best common ancestors of commits a and b - the merge
// base(s) a three-way merge would use as the common starting point.
//
// A commit is a common ancestor when it is reachable from both a and b. The
// *best* common ancestors are the maximal ones: a common ancestor that is a
// proper ancestor of another common ancestor is discarded, because that other,
// lower commit is closer to the tips and a better base. This is git's "best
// common ancestor" definition. For two branches that diverged from a single
// point the result is exactly that point; a criss-cross history (both branches
// merged each other) can legitimately yield more than one base. The result is
// sorted so it is deterministic.
//
// An empty result means a and b share no history at all (for example, two
// independent root commits) - it does NOT mean the branches are up to date.
// Those two situations demand opposite actions from a merge, so a caller must
// never conflate "no merge base" with "already merged"; up-to-date is what
// IsAncestor reports, not what an empty MergeBase reports.
func MergeBase(store *objects.Store, a, b string) ([]string, error) {
	if err := objects.ValidateID(a); err != nil {
		return nil, fmt.Errorf("history: merge base: first commit: %w", err)
	}
	if err := objects.ValidateID(b); err != nil {
		return nil, fmt.Errorf("history: merge base: second commit: %w", err)
	}

	ancA, err := ancestors(store, a)
	if err != nil {
		return nil, err
	}
	ancB, err := ancestors(store, b)
	if err != nil {
		return nil, err
	}

	// Common ancestors are reachable from both a and b.
	var common []string
	for id := range ancA {
		if ancB[id] {
			common = append(common, id)
		}
	}

	// Discard any common ancestor that is a proper ancestor of another common
	// ancestor; what survives is the maximal (lowest) set.
	notBest := make(map[string]bool)
	for _, x := range common {
		for _, y := range common {
			if x == y {
				continue
			}
			isAnc, err := IsAncestor(store, x, y)
			if err != nil {
				return nil, err
			}
			if isAnc {
				notBest[x] = true
				break
			}
		}
	}

	var best []string
	for _, x := range common {
		if !notBest[x] {
			best = append(best, x)
		}
	}
	sort.Strings(best)
	return best, nil
}

// ancestors returns the set of every commit reachable from id by following
// parent links, including id itself. Like IsAncestor it reads commit objects
// only to discover their parents, and it surfaces a read error (rather than a
// silently short set) when a commit on the path is missing from the store.
func ancestors(store *objects.Store, id string) (map[string]bool, error) {
	seen := make(map[string]bool)
	stack := []string{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true

		c, err := readCommit(store, cur)
		if err != nil {
			return nil, err
		}
		stack = append(stack, c.Parents...)
	}
	return seen, nil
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
