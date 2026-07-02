package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/openencrypt/kit/internal/journal"
	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/sig"
	"github.com/openencrypt/kit/internal/worktree"
)

const commitUsage = "kit commit -m <message>"

var commitCmd = &Command{
	Name:    "commit",
	Summary: "Record the working tree as a new commit",
	Usage:   commitUsage,
	Run:     runCommit,
}

func runCommit(env *Env, args []string) error {
	message, err := parseCommitArgs(args)
	if err != nil {
		return err
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	store := objects.NewStore(l.ObjectsDir())

	// A commit is a snapshot of the working tree exactly as it is - there is no
	// staging area to fall out of sync with reality.
	treeID, skipped, err := worktree.Snapshot(store, l.Root)
	if err != nil {
		return err
	}
	for _, p := range skipped {
		fmt.Fprintf(env.Stderr, "kit commit: skipping %s (symlinks and special files are not yet supported)\n", p)
	}
	if treeID == "" {
		return errors.New("nothing to commit (the working tree has no files)")
	}

	// HEAD tells us both which branch to advance and the parent commit. A
	// symbolic HEAD naming an unborn branch (ErrRefNotFound) is the normal
	// initial-commit case: no parent, not an error.
	head, err := repo.ReadHead(l)
	if err != nil {
		return err
	}
	if !head.Symbolic {
		return errors.New("cannot commit while HEAD is detached (not yet supported)")
	}

	var parents []string
	parent, err := repo.ReadRef(l, head.Ref)
	switch {
	case err == nil:
		parents = []string{parent}
	case errors.Is(err, repo.ErrRefNotFound):
		// initial commit: leave parents empty
	default:
		return err
	}

	// Refuse an empty commit: if the snapshot matches the parent's tree, there
	// is nothing new to record.
	if len(parents) == 1 {
		if pc, decErr := readCommit(store, parents[0]); decErr == nil && pc.Tree == treeID {
			return errors.New("nothing to commit, working tree matches the last commit")
		}
	}

	sig, err := signature(env)
	if err != nil {
		return err
	}

	encoded, err := objects.EncodeCommit(objects.Commit{
		Tree:      treeID,
		Parents:   parents,
		Author:    sig,
		Committer: sig,
		Message:   message,
	})
	if err != nil {
		return err
	}
	id, err := store.Write(objects.KindCommit, encoded)
	if err != nil {
		return err
	}

	if err := repo.UpdateRef(l, head.Ref, id); err != nil {
		return err
	}

	// Record the ref move so kit undo can safely reverse it. The old value is
	// the parent (empty on an unborn branch). The ref has already advanced and
	// the commit is valid, so a journal write failure must warn, not fail - the
	// only cost is that this one commit will be invisible to kit undo.
	old := ""
	if len(parents) == 1 {
		old = parents[0]
	}
	if _, jerr := journal.Append(l.JournalFile(), journal.Entry{
		Op:      journal.OpCommit,
		Time:    env.now(),
		Summary: fmt.Sprintf("commit %s %q", id[:10], firstLine(message)),
		Changes: []journal.Change{{Ref: head.Ref, Old: old, New: id}},
	}); jerr != nil {
		fmt.Fprintf(env.Stderr, "kit commit: warning: could not record this commit in the operation journal (kit undo will not see it): %v\n", jerr)
	}

	branch := strings.TrimPrefix(head.Ref, "refs/heads/")
	root := ""
	if len(parents) == 0 {
		root = " (root-commit)"
	}
	fmt.Fprintf(env.Stdout, "[%s%s %s] %s\n", branch, root, id[:10], firstLine(message))
	return nil
}

// parseCommitArgs accepts exactly "-m <message>" and returns the message. Other
// forms (selective commits, editor-based messages) are deliberately deferred.
func parseCommitArgs(args []string) (string, error) {
	if len(args) != 2 || args[0] != "-m" {
		return "", fmt.Errorf("usage: %s", commitUsage)
	}
	msg := args[1]
	if strings.TrimSpace(msg) == "" {
		return "", errors.New("commit message must not be empty")
	}
	return msg, nil
}

// signature builds the author/committer line from the injected environment and
// clock. Identity is sourced from KIT_AUTHOR_NAME and KIT_AUTHOR_EMAIL until kit
// grows a configuration command. The canonical line format is owned by the sig
// package, so kit log parses back exactly what is written here.
func signature(env *Env) (string, error) {
	name := strings.TrimSpace(env.getenv("KIT_AUTHOR_NAME"))
	email := strings.TrimSpace(env.getenv("KIT_AUTHOR_EMAIL"))
	if name == "" || email == "" {
		return "", errors.New("set KIT_AUTHOR_NAME and KIT_AUTHOR_EMAIL to record who is committing")
	}
	return sig.Signature{Name: name, Email: email, When: env.now()}.Format(), nil
}

// readCommit reads and decodes a commit object by id.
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

// firstLine returns the message up to its first newline, for the one-line
// summary printed after a commit.
func firstLine(message string) string {
	if i := strings.IndexByte(message, '\n'); i >= 0 {
		return message[:i]
	}
	return message
}
