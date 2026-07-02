package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
)

// ErrRefNotFound is returned when a reference does not exist yet. This is the
// normal state of a branch that has no commits (an "unborn" branch), not an
// error condition callers must treat as fatal.
var ErrRefNotFound = errors.New("reference not found")

const symbolicPrefix = "ref: "

// Head describes what HEAD points at. In the common case HEAD is symbolic and
// names a branch (Symbolic is true, Ref is e.g. "refs/heads/main"). A detached
// HEAD points straight at a commit (Symbolic is false, Target is the commit id).
type Head struct {
	Symbolic bool
	Ref      string // branch ref path when Symbolic, e.g. "refs/heads/main"
	Target   string // commit id when detached
}

// ReadHead reads and parses the HEAD file.
func ReadHead(l Layout) (Head, error) {
	data, err := os.ReadFile(l.HeadFile())
	if err != nil {
		return Head{}, err
	}
	text := strings.TrimSpace(string(data))
	if rest, ok := strings.CutPrefix(text, symbolicPrefix); ok {
		ref := strings.TrimSpace(rest)
		if ref == "" {
			return Head{}, fmt.Errorf("HEAD names an empty ref")
		}
		return Head{Symbolic: true, Ref: ref}, nil
	}
	if err := objects.ValidateID(text); err != nil {
		return Head{}, fmt.Errorf("HEAD: %w", err)
	}
	return Head{Target: text}, nil
}

// refPath resolves a ref name like "refs/heads/main" to its file inside .kit.
func (l Layout) refPath(ref string) string {
	return filepath.Join(l.Meta, filepath.FromSlash(ref))
}

// SetHeadBranch atomically points HEAD at the branch ref (e.g. "refs/heads/main")
// as a symbolic reference, so kit follows that branch from now on. It is how
// kit switch moves between branches. Callers pass a full ref path; the ref's own
// existence (the branch may be unborn) is not this function's concern.
func SetHeadBranch(l Layout, ref string) error {
	if ref == "" {
		return fmt.Errorf("HEAD ref must not be empty")
	}
	return atomicWrite(l.HeadFile(), []byte(symbolicPrefix+ref+"\n"))
}

// atomicWrite writes data to path via a temporary file in the same directory
// then renames it into place, so a reader never sees a half-written file.
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless no-op once the rename succeeds

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ReadRef returns the commit id a ref points at. It returns ErrRefNotFound if
// the ref does not exist yet, which callers should treat as an unborn branch.
func ReadRef(l Layout, ref string) (string, error) {
	data, err := os.ReadFile(l.refPath(ref))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%s: %w", ref, ErrRefNotFound)
		}
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if err := objects.ValidateID(id); err != nil {
		return "", fmt.Errorf("%s: %w", ref, err)
	}
	return id, nil
}

// UpdateRef atomically points ref at the given commit id, creating the ref (and
// any missing parent directories) if it does not exist. Unlike objects, refs
// are mutable, so the file is left writable.
func UpdateRef(l Layout, ref, id string) error {
	if err := objects.ValidateID(id); err != nil {
		return fmt.Errorf("%s: %w", ref, err)
	}
	dst := l.refPath(ref)
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".tmp-ref-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless no-op once the rename succeeds

	if _, err := tmp.WriteString(id + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

// DeleteRef removes a reference, returning nil if it does not exist so that
// deleting an unborn branch's (absent) ref is a harmless no-op. kit undo uses
// it to reverse an operation that created a ref - undoing the first commit on a
// branch returns that branch to its unborn state - and kit branch -d uses it to
// delete a branch.
//
// A slash-containing name like "feature/login" is stored as a nested ref file
// (refs/heads/feature/login), so removing it would otherwise leave an empty
// "feature" directory behind, which would then block creating a plain branch
// named "feature" (ReadRef would hit the directory). DeleteRef therefore prunes
// the empty parent directories the removal leaves, stopping at refs/heads so it
// can never remove a structural directory that Init created.
func DeleteRef(l Layout, ref string) error {
	refPath := l.refPath(ref)
	err := os.Remove(refPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	pruneEmptyDirs(l.HeadsDir(), filepath.Dir(refPath))
	return nil
}

// pruneEmptyDirs removes dir and its ancestors while they are empty, stopping at
// (and never removing or ascending above) boundary. The HasPrefix guard is the
// safety boundary: only a directory strictly inside boundary is ever removed, so
// the walk can never remove refs/heads itself or anything above it. A non-empty
// directory makes os.Remove fail, which ends the walk; a ref whose parent is
// boundary (a single-component branch like "main") prunes nothing. Failures are
// deliberately ignored - a leftover empty directory is cosmetic, never a
// correctness problem, and the ref removal that mattered already succeeded.
func pruneEmptyDirs(boundary, dir string) {
	for strings.HasPrefix(dir, boundary+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// ResolveHead returns the commit id HEAD ultimately points at. It returns
// ErrRefNotFound when HEAD is a symbolic ref to an unborn branch (no commits
// yet), which is the state of a freshly initialized repository.
func ResolveHead(l Layout) (string, error) {
	head, err := ReadHead(l)
	if err != nil {
		return "", err
	}
	if head.Symbolic {
		return ReadRef(l, head.Ref)
	}
	return head.Target, nil
}
