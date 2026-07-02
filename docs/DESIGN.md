# kit - Design

kit is a from-scratch version control system.
Its goal is not to reinvent everything git does, but to keep git's genuinely good ideas and remove the specific rough edges that cost developers time every day.

## Thesis: the three problems kit exists to fix

git is powerful, but three recurring pain points dominate developer complaints.
kit's design is organized around fixing exactly these, and we resist scope creep beyond them.

### 1. The staging area is a confusing extra state

git has three places a change can live: the working tree, the index (staging area), and the commit history.
The index is a frequent source of confusion: "changes not staged for commit", forgetting `git add`, `git add` then editing again, partially staged files.

**kit's answer:** a two-state model - your working tree and your history.
`kit commit` records the working tree as it is.
Selective commits are an explicit, opt-in operation (`kit commit <paths>`), never an invisible mode you can forget you are in.
There is no persistent index to get out of sync with reality.

### 2. The command surface is inconsistent and hard to discover

In git, one verb does many unrelated things (`git checkout` switches branches, restores files, and creates branches), flags are inconsistent across commands, and discovering the right command is hard.

**kit's answer:** one command does one job, with predictable names.
Switching branches, restoring a file, and creating a branch are three different, clearly named commands.
`kit help` lists every command with a one-line summary; every command explains its own usage.

### 3. Undo is dangerous and hidden

In git, recovering from a mistake means reaching for `reset --hard`, `reflog`, or `revert`, each with different semantics, and some of them can silently discard work.

**kit's answer:** every history-changing operation is recorded in an operation journal, and `kit undo` reverses the most recent one safely.
Undo is a first-class, discoverable command, not tribal knowledge.

## Object model

kit keeps git's best idea: a **content-addressable object store**.
Content is identified by its hash, so identical content is stored once and integrity is verifiable.

- **Hash:** SHA-256 (git historically used SHA-1). Collision resistance is built in from the start.
- **Object id:** `sha256(header || content)` in hex, where the header is `"<kind> <size>\n"`.
- **Kinds:** `blob` (file content), `tree` (a directory listing), and `commit` (a snapshot plus history metadata).
- **Storage:** objects are zlib-compressed and written to `.kit/objects/<first-2-hex>/<remaining-62-hex>`, sharded so no directory grows unbounded.
- **Immutability:** stored objects are written atomically and made read-only. An object never changes; writing identical content is idempotent.

### Object formats

The formats are deliberately text-based so any object stays readable with `kit cat-object`, matching the `"<kind> <size>\n"` header aesthetic.

A **tree** is a directory listing.
Each entry is one line, `<mode> <kind> <id> <name>\n`, where the mode is a git-style octal (`100644` regular file, `100755` executable, `40000` subdirectory) and the id points at a blob (a file) or another tree (a subdirectory).
Entries are sorted by name before encoding, so the same set of children always produces the same bytes and therefore the same id.
The name is the final field so it may contain spaces; names may not contain a newline or a slash (a name is a single path component, not a path).

A **commit** is a snapshot of one tree plus the metadata that links snapshots into a graph:

```
tree <id>
parent <id>        (repeated once per parent, in order)
author <signature>
committer <signature>

<message>
```

The parent list holds zero ids for the first commit, one for a normal commit, and several for a future merge, so the format never has to change to support merges.
A signature is a pre-formatted line such as `Ada Lovelace <ada@example.com> 1700000000 +0000`; keeping it opaque keeps the object codec free of identity and clock concerns, which belong to the porcelain that creates commits.

### References

A **ref** is a mutable pointer from a name to a commit id, stored as a small file under `.kit/refs/`.
`HEAD` records the checked-out branch as a symbolic ref (`ref: refs/heads/main`) or, when detached, a raw commit id.
A branch whose ref file does not exist yet is *unborn* - the normal state of a freshly initialized repository before its first commit - and is reported as a distinct, non-fatal condition rather than a generic error.
Ref writes are atomic (write-to-temp then rename); unlike objects, refs are mutable and stay writable.

### Committing without an index

`kit commit` is the porcelain that realizes the two-state model.
It walks the working tree from the repository root, writing a blob for every file and a tree for every non-empty directory, bottom-up, and returns the id of the root tree - there is no staging area to keep in sync.
The `.kit` metadata directory is never included, and empty directories (including directories that hold only empty directories) are not tracked, matching the familiar rule.
Files are read through their own directory entry rather than by dereferencing, so a symlink is classified as a link and reported as skipped rather than silently followed.
Anything the tree format cannot hold - symlinks, other non-regular files, and names a tree line cannot express (a name containing a newline) - is surfaced to the user as skipped rather than dropped in silence or aborting the whole commit.
A file's execute bit chooses between the `100644` and `100755` modes.

The commit records the resulting tree, the parent taken from the current branch (zero parents for the first commit on an unborn branch), and an author/committer signature.
Identity is read from `KIT_AUTHOR_NAME` and `KIT_AUTHOR_EMAIL`, and the timestamp from an injected clock, so a commit is reproducible under test; neither is invented and no configuration command is assumed yet.
A commit whose snapshot is identical to its parent's tree is refused rather than recorded as an empty commit.
The current branch ref is then advanced to the new commit.

Three cases are deliberately deferred: committing on a detached `HEAD`, selective commits (`kit commit <paths>`), and representing symlinks as a first-class object kind.

## Repository layout

`kit init` creates a `.kit/` directory:

```
.kit/
  objects/            content-addressable object store (sharded)
  refs/
    heads/            branch references
  HEAD                the checked-out branch, e.g. "ref: refs/heads/main"
  config              format version and repository settings
```

The default branch is `main`.

## Code layout

kit is written in Go and ships as a single static binary.

```
main.go                  thin entry point
internal/cli/            command registry, dispatch, and each command
internal/repo/           repository layout, init, discovery, and references
internal/objects/        content-addressable object store and object codecs
internal/worktree/       snapshotting the working tree into blobs and trees
internal/sig/            the author/committer signature format (who and when)
docs/DESIGN.md           this document
```

Commands are values in a single registry and receive an `Env` (stdout, stderr, working directory), so the whole CLI is deterministic and testable without touching real process state.

## Roadmap

Implemented:

- `init`, `hash-object`, `cat-object` (the object store made real).
- The `tree` and `commit` object codecs and the reference primitives (read/update refs, resolve `HEAD`) - the data model a commit is built from.
- `kit commit`: the index-free working-tree walk plus the porcelain that writes a commit and advances the current branch.
- `kit log`: walks the first-parent chain from `HEAD`, newest first, printing each commit with its author and date. The author/committer line format lives in one place (`internal/sig`), so what a commit writes is exactly what the log parses back.

Next, in dependency order:

1. `kit status`, `kit diff` (reading the working tree and history back).
2. Branching and switching as distinct commands; `kit merge`.
3. Selective commits (`kit commit <paths>`), committing on a detached `HEAD`, and symlinks as a first-class object kind.
4. The operation journal and `kit undo`.
