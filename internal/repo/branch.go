package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// HeadsPrefix is the ref namespace under which branches live. A branch named
// "main" is stored as the ref "refs/heads/main".
const HeadsPrefix = "refs/heads/"

// BranchRef returns the full reference path for a branch name, e.g.
// BranchRef("main") == "refs/heads/main". Callers must validate name with
// ValidBranchName first: this only prepends the namespace, it does not sanitize.
func BranchRef(name string) string { return HeadsPrefix + name }

// ValidBranchName reports whether name is a legal branch name, returning a
// descriptive error if not. The rules are a focused subset of git's ref-format
// rules, chosen so that a name can never escape the refs/heads directory or
// otherwise confuse the ref machinery.
//
// The security-critical rules are the ones that stop a name from being resolved
// to a path outside .kit: refPath joins the name onto the metadata directory
// with filepath.Join, which cleans "..", so a name like "../../etc/x" would be
// written outside the repository. Rejecting "..", empty components, and
// leading/trailing slashes closes that hole; the remaining rules (control
// characters, git's special ref characters, ".lock" suffixes, leading dots)
// keep names portable and unambiguous.
func ValidBranchName(name string) error {
	if name == "" {
		return errors.New("branch name must not be empty")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("branch name %q must not begin or end with '/'", name)
	}
	if strings.Contains(name, "//") {
		return fmt.Errorf("branch name %q must not contain an empty path component", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("branch name %q must not contain '..'", name)
	}
	if strings.Contains(name, "@{") {
		return fmt.Errorf("branch name %q must not contain '@{'", name)
	}
	for _, r := range name {
		switch {
		case r <= ' ' || r == 0x7f:
			return fmt.Errorf("branch name %q must not contain whitespace or control characters", name)
		case strings.ContainsRune("~^:?*[\\", r):
			return fmt.Errorf("branch name %q must not contain the character %q", name, r)
		}
	}
	for _, comp := range strings.Split(name, "/") {
		if strings.HasPrefix(comp, ".") {
			return fmt.Errorf("branch name %q must not have a component beginning with '.'", name)
		}
		if strings.HasSuffix(comp, ".lock") {
			return fmt.Errorf("branch name %q must not have a component ending in '.lock'", name)
		}
	}
	return nil
}

// ListBranches returns the names of every born branch (a ref that exists under
// refs/heads), sorted lexicographically. Branch names may contain slashes -
// "feature/login" is stored as a nested ref file - so the heads directory is
// walked recursively and the returned names use forward slashes on every OS.
//
// A repository with no branches yet (nothing committed) yields an empty slice,
// not an error: the heads directory may not exist. Temporary ref files left by
// an interrupted UpdateRef begin with a dot and are skipped, which is safe
// because a valid branch component can never begin with a dot.
func ListBranches(l Layout) ([]string, error) {
	root := l.HeadsDir()
	var names []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, os.ErrNotExist) {
				return nil // no branches yet
			}
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		names = append(names, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}
