package repo

import (
	"errors"
	"os"
	"testing"
)

const (
	idA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	idB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func initRepo(t *testing.T) Layout {
	t.Helper()
	l, err := Init(t.TempDir())
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return l
}

func TestReadHeadSymbolicAfterInit(t *testing.T) {
	l := initRepo(t)
	head, err := ReadHead(l)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if !head.Symbolic {
		t.Fatal("fresh HEAD is not symbolic")
	}
	if want := "refs/heads/" + DefaultBranch; head.Ref != want {
		t.Errorf("HEAD ref = %q, want %q", head.Ref, want)
	}
}

func TestReadHeadDetached(t *testing.T) {
	l := initRepo(t)
	if err := os.WriteFile(l.HeadFile(), []byte(idA+"\n"), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}
	head, err := ReadHead(l)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if head.Symbolic {
		t.Error("detached HEAD reported as symbolic")
	}
	if head.Target != idA {
		t.Errorf("HEAD target = %q, want %q", head.Target, idA)
	}
}

func TestSetHeadBranch(t *testing.T) {
	l := initRepo(t)
	// Point HEAD at a different branch, as kit switch does. It must remain a
	// symbolic ref (not a detached commit id) and name exactly that branch.
	ref := "refs/heads/feature/login"
	if err := SetHeadBranch(l, ref); err != nil {
		t.Fatalf("SetHeadBranch: %v", err)
	}
	head, err := ReadHead(l)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if !head.Symbolic || head.Ref != ref {
		t.Errorf("HEAD = %+v, want a symbolic ref to %q", head, ref)
	}
}

func TestSetHeadBranchRejectsEmpty(t *testing.T) {
	l := initRepo(t)
	if err := SetHeadBranch(l, ""); err == nil {
		t.Fatal("SetHeadBranch(\"\") should fail rather than write an empty HEAD")
	}
}

func TestReadRefUnbornBranch(t *testing.T) {
	l := initRepo(t)
	// A freshly initialized repo has HEAD -> refs/heads/main but no such ref
	// file yet: the branch is unborn, and that must be a recognizable, non-fatal
	// signal, not a generic error.
	_, err := ReadRef(l, "refs/heads/"+DefaultBranch)
	if !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("ReadRef error = %v, want ErrRefNotFound", err)
	}
}

func TestUpdateAndReadRef(t *testing.T) {
	l := initRepo(t)
	ref := "refs/heads/" + DefaultBranch

	if err := UpdateRef(l, ref, idA); err != nil {
		t.Fatalf("UpdateRef: %v", err)
	}
	got, err := ReadRef(l, ref)
	if err != nil {
		t.Fatalf("ReadRef: %v", err)
	}
	if got != idA {
		t.Errorf("ref = %q, want %q", got, idA)
	}

	// A ref is mutable: pointing it somewhere new must overwrite atomically.
	if err := UpdateRef(l, ref, idB); err != nil {
		t.Fatalf("second UpdateRef: %v", err)
	}
	got, err = ReadRef(l, ref)
	if err != nil {
		t.Fatalf("ReadRef after update: %v", err)
	}
	if got != idB {
		t.Errorf("ref after update = %q, want %q", got, idB)
	}
}

func TestUpdateRefCreatesNestedRef(t *testing.T) {
	l := initRepo(t)
	// refs/heads/feature/x requires creating a nested directory that does not
	// exist yet.
	ref := "refs/heads/feature/x"
	if err := UpdateRef(l, ref, idA); err != nil {
		t.Fatalf("UpdateRef nested: %v", err)
	}
	got, err := ReadRef(l, ref)
	if err != nil {
		t.Fatalf("ReadRef nested: %v", err)
	}
	if got != idA {
		t.Errorf("nested ref = %q, want %q", got, idA)
	}
}

func TestUpdateRefRejectsBadID(t *testing.T) {
	l := initRepo(t)
	if err := UpdateRef(l, "refs/heads/bad", "nothex"); err == nil {
		t.Error("UpdateRef accepted a non-id, want error")
	}
}

func TestResolveHeadUnborn(t *testing.T) {
	l := initRepo(t)
	_, err := ResolveHead(l)
	if !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("ResolveHead on unborn branch = %v, want ErrRefNotFound", err)
	}
}

func TestResolveHeadAfterCommit(t *testing.T) {
	l := initRepo(t)
	ref := "refs/heads/" + DefaultBranch
	if err := UpdateRef(l, ref, idA); err != nil {
		t.Fatalf("UpdateRef: %v", err)
	}
	got, err := ResolveHead(l)
	if err != nil {
		t.Fatalf("ResolveHead: %v", err)
	}
	if got != idA {
		t.Errorf("ResolveHead = %q, want %q", got, idA)
	}
}
