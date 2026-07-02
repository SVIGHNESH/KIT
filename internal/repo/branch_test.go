package repo

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestValidBranchNameAccepts checks that ordinary, legal names pass.
func TestValidBranchNameAccepts(t *testing.T) {
	for _, name := range []string{"main", "feature/login", "v1.2.3", "fix-123", "a/b/c"} {
		if err := ValidBranchName(name); err != nil {
			t.Errorf("ValidBranchName(%q) = %v, want nil", name, err)
		}
	}
}

// TestValidBranchNameRejects checks that illegal names are refused. The ".."
// and slash cases are the security-critical ones: without them a name could be
// resolved to a path outside .kit.
func TestValidBranchNameRejects(t *testing.T) {
	for _, name := range []string{
		"",                  // empty
		"/main",             // leading slash
		"main/",             // trailing slash
		"a//b",              // empty component
		"../evil",           // traversal
		"a/../../evil",      // traversal in the middle
		"feature branch",    // space
		"caret^",            // git special char
		"tilde~1",           // git special char
		"colon:x",           // git special char
		"star*",             // git special char
		".hidden",           // leading dot
		"feature/.hidden",   // leading dot in a component
		"main.lock",         // .lock suffix
		"feature/x.lock",    // .lock suffix in a component
		"branch@{upstream}", // @{ sequence
	} {
		if err := ValidBranchName(name); err == nil {
			t.Errorf("ValidBranchName(%q) = nil, want an error", name)
		}
	}
}

// TestBranchRefNamespace checks the ref path is built under refs/heads.
func TestBranchRefNamespace(t *testing.T) {
	if got, want := BranchRef("feature/x"), "refs/heads/feature/x"; got != want {
		t.Errorf("BranchRef = %q, want %q", got, want)
	}
}

// TestListBranchesEmpty verifies a fresh repository (no commits, so no branch
// refs) lists no branches rather than erroring on the missing heads directory.
func TestListBranchesEmpty(t *testing.T) {
	l := initRepo(t)
	names, err := ListBranches(l)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("ListBranches = %v, want none", names)
	}
}

// TestListBranchesSortedWithSlashes verifies branches are returned sorted, with
// nested (slash-containing) names walked and reported with forward slashes.
func TestListBranchesSortedWithSlashes(t *testing.T) {
	l := initRepo(t)
	for _, ref := range []string{"refs/heads/main", "refs/heads/feature/login", "refs/heads/alpha"} {
		if err := UpdateRef(l, ref, idA); err != nil {
			t.Fatalf("UpdateRef %s: %v", ref, err)
		}
	}
	names, err := ListBranches(l)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	want := []string{"alpha", "feature/login", "main"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("ListBranches = %v, want %v", names, want)
	}
}

// TestListBranchesSkipsTempFiles verifies a stray temporary ref file left by an
// interrupted UpdateRef is not reported as a branch. Such files begin with a
// dot, which a valid branch component can never do.
func TestListBranchesSkipsTempFiles(t *testing.T) {
	l := initRepo(t)
	if err := UpdateRef(l, "refs/heads/main", idA); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(l.HeadsDir(), ".tmp-ref-123")
	if err := os.WriteFile(stray, []byte(idB+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	names, err := ListBranches(l)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if !reflect.DeepEqual(names, []string{"main"}) {
		t.Errorf("ListBranches = %v, want [main]", names)
	}
}

// TestBranchNameCannotEscapeMeta is the load-bearing security test: a rejected
// traversal name, if it were ever built into a ref and written, would land
// outside .kit. This proves that BranchRef of a validated name never can - and
// documents the exact attack the validator defends against.
func TestBranchNameCannotEscapeMeta(t *testing.T) {
	l := initRepo(t)
	// ValidBranchName must reject the traversal outright.
	const traversal = "../../../evil"
	if err := ValidBranchName(traversal); err == nil {
		t.Fatalf("ValidBranchName should reject %q", traversal)
	}
	// And demonstrate why: had it been allowed, this is where it would have
	// written. Confirm that location is outside the metadata directory, so the
	// rejection is what keeps writes contained.
	escaped := filepath.Join(l.Meta, filepath.FromSlash(BranchRef(traversal)))
	if strings.HasPrefix(escaped, l.Meta+string(filepath.Separator)) {
		t.Errorf("expected the traversal target %q to be outside %q", escaped, l.Meta)
	}
}
