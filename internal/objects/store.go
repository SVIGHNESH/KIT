// Package objects implements kit's content-addressable object store.
//
// Every object is identified by the SHA-256 hash of a short type header
// followed by its content. Objects are immutable and stored zlib-compressed
// under a two-character shard directory, so a repository can hold millions of
// objects without a single directory growing unbounded.
//
// kit uses SHA-256 (rather than git's historical SHA-1) so the object model is
// collision-resistant from day one.
package objects

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// IDLen is the length, in hex characters, of an object id (SHA-256 = 32 bytes).
const IDLen = sha256.Size * 2

// Kind is the type of a stored object.
type Kind string

const (
	// KindBlob is opaque file content.
	KindBlob Kind = "blob"
	// KindTree is a directory listing: a set of named entries, each pointing
	// at a blob (a file) or another tree (a subdirectory).
	KindTree Kind = "tree"
	// KindCommit is a snapshot of a tree plus history metadata (parents,
	// author, committer, message).
	KindCommit Kind = "commit"
)

// ErrNotFound is returned when an object id is not present in the store.
var ErrNotFound = errors.New("object not found")

// Store is a content-addressable object store backed by a directory.
type Store struct {
	dir string // typically <repo>/.kit/objects
}

// NewStore returns a store rooted at dir. The directory is created lazily on
// the first write.
func NewStore(dir string) *Store { return &Store{dir: dir} }

func header(kind Kind, size int) []byte {
	return []byte(fmt.Sprintf("%s %d\n", kind, size))
}

// ID computes the object id for content of the given kind without storing it.
func ID(kind Kind, content []byte) string {
	h := sha256.New()
	h.Write(header(kind, len(content)))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Store) path(id string) string {
	return filepath.Join(s.dir, id[:2], id[2:])
}

// Write stores content under the given kind and returns its id. Writing is
// idempotent: storing identical bytes twice yields the same id and leaves the
// store unchanged. The object file is written atomically and made read-only to
// reflect that stored objects never change.
func (s *Store) Write(kind Kind, content []byte) (string, error) {
	id := ID(kind, content)
	dst := s.path(id)

	if _, err := os.Stat(dst); err == nil {
		return id, nil // already stored
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	var raw bytes.Buffer
	raw.Write(header(kind, len(content)))
	raw.Write(content)

	shard := filepath.Dir(dst)
	if err := os.MkdirAll(shard, 0o755); err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(shard, ".tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless no-op once the rename succeeds

	zw := zlib.NewWriter(tmp)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		tmp.Close()
		return "", err
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpName, 0o444); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", err
	}
	return id, nil
}

// Read returns the kind and content of the object with the given id.
func (s *Store) Read(id string) (Kind, []byte, error) {
	if err := ValidateID(id); err != nil {
		return "", nil, err
	}

	f, err := os.Open(s.path(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, fmt.Errorf("%s: %w", id, ErrNotFound)
		}
		return "", nil, err
	}
	defer f.Close()

	zr, err := zlib.NewReader(f)
	if err != nil {
		return "", nil, fmt.Errorf("object %s: %w", id, err)
	}
	defer zr.Close()

	raw, err := io.ReadAll(zr)
	if err != nil {
		return "", nil, fmt.Errorf("object %s: %w", id, err)
	}

	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		return "", nil, fmt.Errorf("object %s: malformed header", id)
	}
	kindStr, sizeStr, ok := strings.Cut(string(raw[:nl]), " ")
	if !ok {
		return "", nil, fmt.Errorf("object %s: malformed header", id)
	}
	size, err := strconv.Atoi(sizeStr)
	if err != nil {
		return "", nil, fmt.Errorf("object %s: bad size %q", id, sizeStr)
	}
	content := raw[nl+1:]
	if len(content) != size {
		return "", nil, fmt.Errorf("object %s: size mismatch (header %d, got %d)", id, size, len(content))
	}
	return Kind(kindStr), content, nil
}

// Has reports whether an object with the given id is present.
func (s *Store) Has(id string) bool {
	if ValidateID(id) != nil {
		return false
	}
	_, err := os.Stat(s.path(id))
	return err == nil
}

// ValidateID checks that id is a syntactically valid object id.
func ValidateID(id string) error {
	if len(id) != IDLen {
		return fmt.Errorf("invalid object id %q: want %d hex chars, got %d", id, IDLen, len(id))
	}
	if _, err := hex.DecodeString(id); err != nil {
		return fmt.Errorf("invalid object id %q: not hexadecimal", id)
	}
	return nil
}
