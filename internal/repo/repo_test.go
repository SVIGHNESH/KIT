package repo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInitCreatesLayout(t *testing.T) {
	dir := t.TempDir()

	l, err := Init(dir)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}

	for _, p := range []string{l.Meta, l.ObjectsDir(), l.RefsDir(), l.HeadsDir()} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected directory %s: %v", p, err)
		}
		if !info.IsDir() {
			t.Errorf("%s is not a directory", p)
		}
	}

	head, err := os.ReadFile(l.HeadFile())
	if err != nil {
		t.Fatalf("read HEAD: %v", err)
	}
	if want := "ref: refs/heads/" + DefaultBranch + "\n"; string(head) != want {
		t.Errorf("HEAD = %q, want %q", head, want)
	}

	cfg, err := os.ReadFile(l.ConfigFile())
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if len(cfg) == 0 {
		t.Error("config is empty")
	}
}

func TestInitRejectsExisting(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatalf("first Init: %v", err)
	}
	if _, err := Init(dir); !errors.Is(err, ErrExists) {
		t.Fatalf("second Init error = %v, want ErrExists", err)
	}
}

func TestDiscoverFromSubdirectory(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(root); err != nil {
		t.Fatalf("Init: %v", err)
	}

	sub := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	l, err := Discover(sub)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	// The temp dir path may contain symlinks (e.g. /var -> /private/var on
	// macOS); compare via EvalSymlinks to avoid a spurious mismatch.
	gotRoot, _ := filepath.EvalSymlinks(l.Root)
	wantRoot, _ := filepath.EvalSymlinks(root)
	if gotRoot != wantRoot {
		t.Errorf("Root = %s, want %s", gotRoot, wantRoot)
	}
}

func TestDiscoverNoRepo(t *testing.T) {
	dir := t.TempDir()
	if _, err := Discover(dir); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Discover error = %v, want ErrNotFound", err)
	}
}
