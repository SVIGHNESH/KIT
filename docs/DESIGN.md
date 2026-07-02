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
- **Kinds:** `blob` (file content) today; `tree` and `commit` as history support lands.
- **Storage:** objects are zlib-compressed and written to `.kit/objects/<first-2-hex>/<remaining-62-hex>`, sharded so no directory grows unbounded.
- **Immutability:** stored objects are written atomically and made read-only. An object never changes; writing identical content is idempotent.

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
internal/repo/           repository layout, init, and discovery
internal/objects/        content-addressable object store
docs/DESIGN.md           this document
```

Commands are values in a single registry and receive an `Env` (stdout, stderr, working directory), so the whole CLI is deterministic and testable without touching real process state.

## Roadmap

Implemented: `init`, `hash-object`, `cat-object` (the object store made real).

Next, in dependency order:

1. `tree`/`commit` objects and a `kit commit` that snapshots the working tree (no index).
2. `kit log`, `kit status`, `kit diff`.
3. Branching and switching as distinct commands; `kit merge`.
4. The operation journal and `kit undo`.
