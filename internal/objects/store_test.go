package objects

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReadRoundTrip(t *testing.T) {
	s := NewStore(t.TempDir())
	content := []byte("hello, kit\n")

	id, err := s.Write(KindBlob, content)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if len(id) != IDLen {
		t.Fatalf("id length = %d, want %d", len(id), IDLen)
	}

	kind, got, err := s.Read(id)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if kind != KindBlob {
		t.Errorf("kind = %q, want %q", kind, KindBlob)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content = %q, want %q", got, content)
	}
}

func TestIDIsDeterministic(t *testing.T) {
	content := []byte("determinism")
	if ID(KindBlob, content) != ID(KindBlob, content) {
		t.Error("ID is not stable for identical input")
	}
	if ID(KindBlob, content) == ID(KindBlob, []byte("different")) {
		t.Error("ID collided for different input")
	}
}

func TestWriteIsIdempotent(t *testing.T) {
	s := NewStore(t.TempDir())
	content := []byte("write me twice")

	id1, err := s.Write(KindBlob, content)
	if err != nil {
		t.Fatalf("first Write: %v", err)
	}
	id2, err := s.Write(KindBlob, content)
	if err != nil {
		t.Fatalf("second Write: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("ids differ: %s vs %s", id1, id2)
	}
}

func TestObjectIsShardedAndImmutable(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	id, err := s.Write(KindBlob, []byte("shard me"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	p := filepath.Join(dir, id[:2], id[2:])
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("object not found at sharded path %s: %v", p, err)
	}
	if perm := info.Mode().Perm(); perm&0o200 != 0 {
		t.Errorf("stored object is writable (mode %o); objects must be immutable", perm)
	}
}

func TestReadMissing(t *testing.T) {
	s := NewStore(t.TempDir())
	missing := "0000000000000000000000000000000000000000000000000000000000000000"
	if _, _, err := s.Read(missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Read error = %v, want ErrNotFound", err)
	}
}

func TestReadRejectsBadID(t *testing.T) {
	s := NewStore(t.TempDir())
	for _, bad := range []string{"", "abc", "xyz"} {
		if _, _, err := s.Read(bad); err == nil {
			t.Errorf("Read(%q) succeeded, want error", bad)
		}
	}
}

func TestHas(t *testing.T) {
	s := NewStore(t.TempDir())
	id, err := s.Write(KindBlob, []byte("present"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !s.Has(id) {
		t.Error("Has returned false for a stored object")
	}
	if s.Has("deadbeef") {
		t.Error("Has returned true for an invalid id")
	}
}
