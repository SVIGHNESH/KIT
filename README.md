# kit

A friendlier, safer version control system.

kit is a from-scratch VCS built in Go.
It keeps the parts of git that work well - content-addressable storage and immutable history - and removes the three rough edges that cost developers the most time:

1. **No confusing staging area.** kit has a two-state model: your working tree and your history. There is no index to forget about or get out of sync.
2. **A consistent, discoverable command surface.** One command does one job, names are predictable, and `kit help` shows you everything.
3. **Safe, first-class undo and redo.** Every history-changing operation is journaled, and `kit undo` / `kit redo` walk that log back and forth without silently losing work.

See [docs/DESIGN.md](docs/DESIGN.md) for the full rationale and object model.

> Status: early. The object store, an index-free `kit commit`, `kit status`, `kit diff`, `kit log`, a journaled `kit undo`/`kit redo` pair with a `kit journal` browser, `kit branch` (list/create/journaled delete), `kit switch` (move between branches), and `kit merge` (fast-forward and up-to-date) are in place; the three-way merge of diverged branches is next on the roadmap.

## Build

```sh
go build -o kit .
```

## Try it

```sh
mkdir demo && cd demo
kit init                       # Initialized empty kit repository in .../demo/.kit
echo "hello, kit" > note.txt

export KIT_AUTHOR_NAME="Ada Lovelace"
export KIT_AUTHOR_EMAIL="ada@example.com"
kit commit -m "first commit"   # [main (root-commit) 1a2b3c4d5e] first commit

kit log                        # show the history, newest first

echo "second thoughts" > note.txt
kit status                     # one list of what changed since the last commit
kit commit -m "second commit"
kit undo                       # take it back - moves main to the previous commit
                               # your note.txt is left exactly as it is
kit redo                       # changed your mind again - re-applies that commit

kit branch feature            # create a branch at the current commit (no switch)
kit switch feature            # move onto it; the working tree follows HEAD
echo "feature work" > feature.txt
kit commit -m "work on feature"  # feature is now one commit ahead of main
kit switch main               # ...and back; kit refuses if you have uncommitted work

kit merge feature             # Fast-forward: main now matches feature
kit undo                       # reverse the merge - main moves back, feature's work
                               # stays in your tree as uncommitted changes, nothing lost

kit branch -d feature         # delete a branch - no -d/-D split, no reflog needed
kit undo                       # ...because deletion is undoable: feature is back

kit journal                    # see every operation, and what undo will reverse next
```

`kit commit` snapshots your working tree exactly as it is - there is no staging
area to remember. Author identity comes from `KIT_AUTHOR_NAME` and
`KIT_AUTHOR_EMAIL` until kit grows a configuration command. `kit log` then walks
the history back from `HEAD`, newest commit first.

`kit status` shows what differs between your working tree and the last commit as
a single list - `new:`, `modified:`, `deleted:` - not git's three-way split of
staged, unstaged, and untracked changes. Because there is no index, there is only
one question to answer: does this file match the last commit? It is read-only and
writes nothing to the object store.

`kit diff` shows the actual content of those changes as a unified diff - the same familiar `---`/`+++`/`@@` format git and `patch` use, so existing tools and eyes read it unchanged.
It diffs exactly the files `kit status` lists (they share one comparison), reports added and deleted files against `/dev/null`, notes a mode-only change without a spurious body, and skips a line diff for binary files.
Because kit compares physical lines that carry their trailing newline, even adding or removing a file's final newline shows up as a real change.

`kit undo` reverses the most recent history-changing operation. Undoing a commit
only moves a branch pointer back - it never touches your working tree, so it
cannot lose work the way `git reset --hard` can. If the branch has moved on since
that operation, undo refuses rather than discard the newer state. A second
`kit undo` reverses the commit before that one.

`kit redo` is the other half of that pair: it re-applies the operation the most
recent undo reversed, unwinding the undo stack last-in-first-out. Like undo it
only moves a branch pointer and never touches your working tree. Once you make a
new commit after undoing, that commit takes the slot redo would have re-applied
into, so redo steps aside rather than clobber it - the undo/redo pair is for
changing your mind, and a real commit always wins.

`kit journal` shows that operation log, newest first - kit's honest, readable
answer to git's obscure reflog. It lists every history-changing operation
(commits, deletions, and the undos and redos themselves), marks the entry a fresh `kit undo`
would reverse next, and labels entries that have already been undone. The marker
is driven by the very function `kit undo` consults, so the journal can never point
at a different operation than undo would actually perform. Nothing is hidden:
where git's reflog quietly rewrites, kit's journal is a literal, append-only
record you can read before you trust the undo button.

`kit branch` is several clearly separate jobs, not git's one overloaded `checkout`:
with no argument it lists your branches (marking the one you are on, and showing
even an unborn current branch that git would hide), with a name it creates a
new branch pointing at the current commit without switching to it, and with
`-d <name>` it deletes a branch. Deletion has no `-d`/`-D` split and needs no
reflog: because the removal is journaled, `kit undo` brings the branch back at
exactly the commit it held, so kit can make deletion safe by making it
reversible rather than by refusing it. Branch names
are validated so one can never escape the repository's metadata directory.

`kit switch <branch>` moves onto another branch - the second half of git's
overloaded `checkout`, kept as its own verb. It updates your working tree to
match the branch's snapshot (writing files it has, removing files it does not,
and pruning any directory left empty) and points `HEAD` at it. It is safe by
default: if you have uncommitted changes that switching would overwrite, kit
refuses and leaves your working tree and `HEAD` exactly as they were, rather than
silently discarding work.

`kit merge <branch>` joins another branch into the one you are on. When the two
have not diverged, the merge is a fast-forward: the current branch simply advances
to the other's commit and your working tree follows, refusing a dirty tree just as
`kit switch` does. If the target is already in your history, kit says so and does
nothing. When both branches have committed since their common ancestor they have
genuinely diverged, and kit refuses rather than guess - the three-way merge that
resolves that case is being built underneath (the diff3 content-merge engine and
git-style conflict markers in `internal/merge`, and now the tree-level merge in
`worktree.MergeManifests` that reconciles both branches' whole file trees against
their common ancestor; the merge-commit porcelain that drives them is next).
Unlike `kit switch`, a fast-forward
moves your branch's tip, so it is journaled: `kit undo` reverses the merge by
moving the pointer back without touching your working tree, exactly the way it
undoes a commit.

## Commands

| Command | Description |
| --- | --- |
| `kit init [dir]` | Create an empty kit repository |
| `kit status` | Show what has changed since the last commit |
| `kit diff` | Show the content of changes since the last commit |
| `kit commit -m <message>` | Record the working tree as a new commit |
| `kit log` | Show the commit history of the current branch |
| `kit branch [name]` | List branches, or create a new one |
| `kit branch -d <name>` | Delete a branch (journaled, so `kit undo` restores it) |
| `kit switch <branch>` | Move to another branch, updating the working tree |
| `kit merge <branch>` | Merge another branch into the current one (fast-forward) |
| `kit journal` | Show the operation log and what `kit undo` will reverse next |
| `kit undo` | Safely reverse the most recent history-changing operation |
| `kit redo` | Re-apply the most recently undone operation |
| `kit help` | List all commands |
| `kit version` | Print the kit version |

### Low-level (plumbing)

These expose the object store directly.
They exist to build and test the foundation; the everyday, friendly commands (`commit`, `log`, `undo`) do not require touching these.

| Command | Description |
| --- | --- |
| `kit hash-object <file>` | Store a file in the object database and print its id |
| `kit cat-object <id>` | Print the contents of a stored object |

## Development

```sh
go test ./...     # run the test suite
go vet ./...      # static checks
gofmt -l .        # formatting (should print nothing)
```
