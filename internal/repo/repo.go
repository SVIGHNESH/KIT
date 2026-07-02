// Package repo defines the on-disk layout of a kit repository and the
// primitives for creating and locating one.
package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// MetaDir is the metadata directory kit creates at a repository root.
	MetaDir = ".kit"

	// FormatVersion identifies the on-disk repository format. It is written
	// into the config at init time so that future versions can detect and
	// migrate older repositories.
	FormatVersion = 1

	// DefaultBranch is the branch HEAD points at in a freshly initialized
	// repository. kit uses "main" rather than git's historical "master".
	DefaultBranch = "main"
)

// Errors returned by this package. Callers should compare with errors.Is.
var (
	// ErrExists is returned when initializing a directory that already
	// contains a kit repository.
	ErrExists = errors.New("repository already initialized")

	// ErrNotFound is returned when no repository can be located.
	ErrNotFound = errors.New("not a kit repository")
)

// Layout holds the resolved paths of a repository. All paths are absolute.
type Layout struct {
	Root string // working-tree root (the parent of the .kit directory)
	Meta string // the .kit directory itself
}

// ObjectsDir is the content-addressable object store.
func (l Layout) ObjectsDir() string { return filepath.Join(l.Meta, "objects") }

// RefsDir holds references (branches, tags).
func (l Layout) RefsDir() string { return filepath.Join(l.Meta, "refs") }

// HeadsDir holds branch references.
func (l Layout) HeadsDir() string { return filepath.Join(l.RefsDir(), "heads") }

// HeadFile records the currently checked-out branch or commit.
func (l Layout) HeadFile() string { return filepath.Join(l.Meta, "HEAD") }

// ConfigFile holds repository configuration.
func (l Layout) ConfigFile() string { return filepath.Join(l.Meta, "config") }

// JournalFile is the append-only log of history-changing operations that
// kit undo reverses.
func (l Layout) JournalFile() string { return filepath.Join(l.Meta, "journal") }

// Init creates a new, empty repository rooted at dir and returns its layout.
// It fails with ErrExists if dir already contains one.
func Init(dir string) (Layout, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return Layout{}, err
	}
	l := Layout{Root: root, Meta: filepath.Join(root, MetaDir)}

	if _, err := os.Stat(l.Meta); err == nil {
		return Layout{}, ErrExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return Layout{}, err
	}

	for _, d := range []string{l.Meta, l.ObjectsDir(), l.RefsDir(), l.HeadsDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return Layout{}, err
		}
	}

	head := fmt.Sprintf("ref: refs/heads/%s\n", DefaultBranch)
	if err := os.WriteFile(l.HeadFile(), []byte(head), 0o644); err != nil {
		return Layout{}, err
	}

	config := fmt.Sprintf("# kit repository configuration\nformat = %d\ndefault_branch = %s\n",
		FormatVersion, DefaultBranch)
	if err := os.WriteFile(l.ConfigFile(), []byte(config), 0o644); err != nil {
		return Layout{}, err
	}

	return l, nil
}

// Discover walks up from dir looking for a repository and returns its layout.
// It returns ErrNotFound if none is present in dir or any ancestor.
func Discover(dir string) (Layout, error) {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return Layout{}, err
	}
	for {
		meta := filepath.Join(cur, MetaDir)
		if info, err := os.Stat(meta); err == nil && info.IsDir() {
			return Layout{Root: cur, Meta: meta}, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return Layout{}, ErrNotFound
		}
		cur = parent
	}
}
