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
`kit branch` is the first of these: with no argument it lists branches, and with a name it *creates* a branch without switching to it - creating and moving are deliberately kept apart, so `kit switch` (still on the roadmap) will own the moving.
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

### Branching

`kit branch` lists branches (no argument), creates one (a name), or deletes one (`-d <name>`), and never switches - moving between branches is `kit switch`'s job.
Listing walks `refs/heads` recursively so a slash-containing name like `feature/login` is reported whole, marks the current branch with `*`, and - unlike git - shows even an unborn current branch (`* main (no commits yet)`) so a fresh repository never leaves you guessing which branch you are on.
Creation points the new branch at the commit `HEAD` resolves to, refuses a name that already exists, and refuses outright on an unborn branch because there is no commit to point at.
A branch name is validated *before any filesystem access*: the ref path is built by joining the name onto `.kit`, which would resolve `..` and absolute components to a location outside the repository, so the validator rejects `..`, empty components, leading and trailing slashes, control characters, and git's reserved ref characters.
This is a security boundary, and a test drives the whole command with a traversal name (`../../../evil`) to prove nothing is written outside `refs/heads`.
Creating a branch is deliberately *not* journaled: it loses no work, so there is nothing for `kit undo` to protect, and journaling it would push the destructive operations users actually reach undo for (a bad commit) down the undo stack behind a harmless bookmark. Branch *deletion*, which can lose a branch, is where journaling earns its keep.

#### Deleting a branch, safely

`kit branch -d <name>` removes a branch, and it is where kit's undo thesis pays off most visibly.
git splits deletion into `-d` (refuse if the branch holds commits no other branch has) and `-D` (delete anyway), and even then a mistaken `-D` leaves you reconstructing the lost tip from the reflog.
That whole apparatus exists because in git a deletion can silently lose work.
kit needs none of it: it has a single delete verb, and instead of guarding the deletion it makes the deletion *reversible*.
The removal is recorded in the operation journal first, so `kit undo` restores the branch at exactly the commit it held - the same ref-only, working-tree-untouched undo that reverses a commit, applied to a deletion.
The deletion's journal `Change` records the branch moving from its commit id to the empty value (a removed ref), which is the mirror image of the initial commit that created a branch from nothing; undo reverses it by writing the id back.

Two safety properties make this trustworthy.
First, deletion refuses to remove the branch `HEAD` is on: doing so would strand `HEAD` on a ref that no longer exists.
Under a detached `HEAD` there is no current branch, so any branch may be deleted.
Second, and unlike every other journaled operation, deletion writes its journal entry *before* touching the ref, and aborts the whole command if that write fails.
This is a deliberate departure from the commit path, where the journal is written last.
The asymmetry is principled: a commit's durable artifact is the commit object, which exists on its own, so a failed journal write only makes the commit invisible to undo - the work is still safe.
A deleted branch's recoverability, by contrast, lives *entirely* in the journal entry, so if kit cannot record the deletion it must not perform it, or "run `kit undo` to bring it back" would be a lie.
The residual case - journal written, but the ref removal then fails - is self-neutralizing: undo's safety check sees the ref still holds its id (not the recorded empty value) and refuses, so nothing is corrupted.

Deletion is validated with the same traversal-proof rules as creation, and this matters more here because the sink is `os.Remove`: an unvalidated `kit branch -d ../../HEAD` would resolve to `.kit/HEAD` and *delete* it.
A dedicated test drives the whole command with that name and asserts both that it is refused and that `.kit/HEAD` still exists afterward, since "returns an error" alone would not prove the file was not removed.

Because a slash-named branch like `feature/login` is stored as a nested ref file, removing it would leave an empty `refs/heads/feature` directory that a later plain branch named `feature` could not be created over; `repo.DeleteRef` therefore prunes the empty parent directories a removal leaves, using the same bounded walk as `worktree.Checkout` (stopping at `refs/heads`, so no structural directory `init` created is ever removed).
One inherent limitation remains and is shared with git: kit's file-based refs cannot hold both `feature` and `feature/login` at once (git's loose refs cannot either), so creating or restoring a branch whose name collides this way fails rather than corrupting the namespace - a directory/file-conflict guard at branch creation, matching git's, is future work.

### Switching branches

`kit switch <branch>` moves onto an existing branch - the second half of git's overloaded `checkout`, kept as its own verb precisely because switching, creating, and restoring are unrelated jobs.
It does two things: it materializes the branch's snapshot into the working tree, and it points `HEAD` at the branch.

The branch must already exist; switching never creates one (that is `kit branch`'s job), so a name that is not a born branch is a clear error rather than a silent creation.
The name is validated with the same traversal-proof rules as `kit branch`, since it too becomes a ref path.

Materialization reuses kit's comparable *manifests*: the target's `TreeManifest` describes what the working tree should hold, and a read-only `Scan` describes what it holds now.
`worktree.Checkout` reconciles the two - it writes or overwrites every file whose content or mode differs, deletes every file the target no longer has, and prunes any directory a deletion leaves empty.
Deletions run before writes, so a path that flips between a file and a directory across the two branches (a file `a` becoming a directory `a/b`, or the reverse) resolves cleanly in either direction.
The prune walk stops at the repository root and only ever removes a directory strictly inside it, so it can never climb out of the working tree; and `os.WriteFile` will not change a pre-existing file's mode, so an execute-bit flip is applied with an explicit `chmod`.

Safety is the whole point of the command, and it is the same safety property `kit undo` has, applied to the working tree instead of a ref.
Before touching a single byte, switch compares the working tree against the current commit; if they differ, switching would overwrite uncommitted changes that no commit is holding, so it refuses and lists them, leaving both the working tree and `HEAD` exactly as they were.
Every fallible read - resolving the target, building its manifest, scanning the working tree - happens before the first write, and the working tree is materialized before `HEAD` moves: a switch that fails partway leaves `HEAD` on the old branch so `kit status` shows the mismatch honestly, rather than moving `HEAD` first and making a failed switch look clean.

Switching is deliberately *not* journaled, for the same reason branch creation is not and consistent with `kit undo`'s defining guarantee that undo never touches the working tree.
A switch loses no committed work - the branch you left still points where it did, and because switch refuses on a dirty tree there are no uncommitted changes to lose - so there is nothing for undo to protect.
Journaling it would also break undo's contract: reversing a switch would have to restore the working tree, which undo, by design, must never do.
Symlinks and other files kit cannot represent are outside both manifests, so switch leaves them untouched, consistent with kit skipping them everywhere else.

The safety check compares the working tree against the *current* commit only, never the target, which makes it deliberately conservative in one reachable corner: after `kit undo` un-borns the current branch, the working tree still holds files that branch no longer records, so switch reports them as uncommitted and refuses even if the target branch holds exactly those files.
This errs toward refusing rather than toward silently overwriting - the correct direction - and the way forward is to commit (or undo further) first; comparing the working tree against the target as well is a future refinement.
Switch is also the first command that makes `kit undo` visibly affect a branch you are not standing on: commit on `main`, `kit switch feature`, then `kit undo` rewinds `main` (the most recent journaled operation) while you stand on `feature`, working tree untouched - consistent with undo always reversing the most recent history-changing operation.

### Merging branches

`kit merge <branch>` joins another branch into the one you are on.
A merge always merges *into* the current branch, so a detached `HEAD` - which has no branch to advance - is refused, consistent with `kit commit`.

The commit graph decides what kind of merge is possible, and kit reads that graph through one primitive: `history.IsAncestor`, which reports whether one commit is reachable from another by following parent links.
The walk follows *every* parent of every commit (not just the first) with a visited set, so it stays correct and terminating once merge commits give a commit more than one parent - the multi-parent commit format has always anticipated this.
Three cases follow:

- **Already up to date.** If the target is already contained in the current branch's history (`IsAncestor(target, HEAD)`), there is nothing to do.
- **Fast-forward.** If the current commit is contained in the target's history (`IsAncestor(HEAD, target)`), the branches have not diverged: the current branch simply advances to the target's tip.
- **Diverged.** Otherwise both branches have committed since their common ancestor, and joining them needs a real three-way merge, which is still on the roadmap. kit refuses with a clear message rather than doing anything surprising.

A fast-forward does two things: it advances the current branch ref to the target's commit, and it materializes that commit's snapshot into the working tree.
Because it writes the working tree, it carries the same safety rule as `kit switch`: it refuses when the working tree has uncommitted changes (there is no commit holding them, so overwriting would lose work), and every fallible read happens before the first byte is written.
The working tree is materialized *before* the ref advances, so a fast-forward that fails partway leaves the branch at the old commit and `kit status` shows the mismatch honestly.

The one genuinely new decision is that a fast-forward *is* journaled, where `kit switch` is not - and the distinction is precise, not incidental.
`kit switch` moves no branch tip; it only repoints `HEAD` between two branches that both keep pointing where they did, and its sole durable effect (materializing the working tree) is something `kit undo` must never reverse, so there is nothing for the journal's ref machinery to record.
A fast-forward, by contrast, advances the *current branch's tip* (`main`: A -> C) - a history change of exactly the same kind as a commit - so journaling it satisfies kit's rule that every history-changing operation is recorded, and keeps `kit journal` honest rather than leaving an invisible branch move the way git's reflog opacity would.
Undo needs no new logic: its op-agnostic machinery reverses the recorded `{Ref: main, Old: A, New: C}` by moving the ref back to A without touching the working tree.
The result mirrors undoing a commit exactly - `main` returns to A, the merged content stays in the working tree as uncommitted work, and nothing is lost - and `kit redo` re-applies the fast-forward the same way.

### The three-way merge engine

The **Diverged** case above needs a genuine three-way merge, and its hardest part - reconciling the *content* of a file both branches edited - is built as a standalone engine in `internal/merge`, ahead of the porcelain that will drive it.
This is the same rhythm as `internal/textdiff` and `history.MergeBase`: a pure, exhaustively tested algorithm before any wiring.

`merge.Merge3(base, ours, theirs)` performs the classic diff3 reconciliation on one file, given its three versions as line sequences: the common ancestor (`base`), the current branch (`ours`), and the branch being merged (`theirs`).
It decides the merged content region by region.
Using the same Myers matching `kit diff` relies on, it finds which `base` lines survive unchanged in `ours` and which survive unchanged in `theirs`; a line unchanged in *both* is a synchronization point, a stable anchor shared by all three versions.
Between two consecutive anchors lies one region per version, and that triple is reconciled by a simple rule: if `ours` equals `base` there, only `theirs` changed it, so `theirs` wins; if `theirs` equals `base`, `ours` wins; if `ours` equals `theirs`, both made the same change and it wins; otherwise the two sides disagree and the region is a **conflict**.
This is exactly the merge a developer expects - two people editing different parts of a file merge silently, and only a true overlap stops to ask.

Because an anchor must be unchanged on *both* sides, two edits with no surviving common line between them fall into a single region and conflict together, even when the edited lines are merely adjacent rather than overlapping.
That is the conservative, correct diff3 behavior, and it is pinned by a test so a later refinement is a deliberate choice rather than an accident.

This gives the engine a strong safety property: it can over-conflict but can never silently mismerge.
Every clean region is locally correct no matter how the anchors were chosen, because an anchor is a line genuinely shared by all three versions and one of the three clean rules provably holds; concatenating locally-correct regions separated by shared lines is globally correct.
So the worst failure mode is a spurious conflict a human then resolves, never corrupted content presented as a clean merge.

The engine returns *structured* chunks (each either clean merged lines or a conflict carrying all three sides), and a separate `Result.Render` inserts the git-style `<<<<<<<` / `=======` / `>>>>>>>` markers with caller-supplied branch labels.
Keeping the markers out of the merge logic is deliberate: the branch-name labels belong to the porcelain, and the engine stays a pure function of its three inputs.
Like the differ, the engine is agnostic about what a "line" is - it compares opaque strings - so the porcelain feeds it the same physical lines (each carrying its trailing newline) `kit diff` uses, and the merged output concatenates back to exact file bytes, consistent with blob ids.
Content is all this layer reconciles: binary files (never fed to a line merge), file modes, and whole-path additions or deletions are the tree-level merge's concern, layered on top of this.

Its correctness rests on discriminating property tests rather than fixed examples, which pass even a subtly wrong implementation.
The load-bearing one is a reconstruction analog of the differ's: over thousands of generated triples, when only one side changed `base` the merge must reproduce that side's content *exactly* with no conflict, which catches any region-slicing off-by-one.
A symmetry property asserts that swapping `ours` and `theirs` yields the same conflicts with the two sides mirrored.

### The tree-level merge

`merge.Merge3` reconciles one file; a diverged merge reconciles a whole *tree*.
`worktree.MergeManifests(store, base, ours, theirs, oursLabel, theirsLabel)` is the layer between the commit graph and the content engine.
It takes the three sides as flat `Manifest`s (path -> `{mode, blob id}`), the same shape `kit status` and `kit diff` already compare, produced from committed trees by `TreeManifest`.
Walking the sorted union of their paths, it classifies each path from the presence and equality of its three entries and applies the three-way rule one level up from lines:

- a path only one side changed (the other still equals `base`) is taken from that side;
- a path both sides changed identically is taken as-is;
- a path both sides changed differently is reconciled by content - routed through `merge.Merge3` when it is text, or reported as a whole-file conflict when any version is binary (a `NUL`-byte heuristic decides), since line markers spliced into binary bytes would be meaningless;
- a path one side modified and the other deleted is a **modify/delete conflict** - kept, with the modified content, so a human decides rather than silently losing an edit or silently resurrecting a deleted file;
- the file mode is reconciled the same three-way way (a one-sided mode change is taken cleanly; with just the two modes `kit` has, a mode conflict is reachable only when both branches *add* the path with different modes - and when they add the same content, that mode disagreement is the sole conflict on the path).

The result is a `MergeResult`: a merged `Manifest` and a sorted list of conflicting paths.
Crucially the merged manifest is *directly checkout-able* - every entry, including the conflict-marker files, references a blob the merge already wrote to the store - so the porcelain can materialize it with the existing `Checkout` and, when there are no conflicts, write a two-parent merge commit from it.
Conflicting paths carry a blob holding the git-style markers `merge.Result.Render` produces, labelled with the two branch names, so the working tree a developer lands in already shows the conflicts to resolve.

Writing that merged manifest into the tree a commit records is `worktree.WriteManifest` - the exact inverse of `TreeManifest`.
It partitions a flat `Manifest` by first path component, recurses into each subdirectory, and writes the nested tree objects bottom-up, returning the root tree id (the empty manifest yields the empty string, matching `Snapshot`).
It writes only tree objects: every entry's blob is already stored (by `Snapshot` or by `MergeManifests`), so a tree entry references a blob by id alone.
A load-bearing invariant test asserts `WriteManifest(Scan(root))` produces the *same* root tree id as `Snapshot(root)`'s own bottom-up walk, so a merge commit's tree is built byte-for-byte the way a normal commit's tree is and the two paths cannot drift.
`WriteManifest` requires a manifest free of file/directory conflicts (no key may be a strict path-prefix of another, e.g. both `a` and `a/b`); such a manifest cannot be a tree and is rejected rather than corrupted.
A single committed tree never has that shape, but `MergeManifests` can synthesize it by taking a one-sided add of `a` from one branch and of `a/b` from the other, so detecting that D/F conflict before calling `WriteManifest` is the porcelain's job (below).

This keeps the same safety character as the content engine: it can over-conflict (a modify/delete or a mode disagreement is surfaced rather than guessed) but never silently drops or mismerges a change.
The tests are the discriminating cases, not the trivial ones: the disjoint clean merge (both branches editing one file in non-overlapping regions - the differentiator that must *not* conflict), the modify/delete and add/add and both-modified overlap conflicts, and the binary routing that must keep content verbatim instead of line-merging it.

Two boundaries are deliberately left to the still-to-come porcelain.
`MergeManifests` takes a *single* base, so a criss-cross history - which `history.MergeBase` can legitimately report as two or more bases - must first be reduced to one synthetic base (git's recursive-merge approach merges the bases themselves).
And `kit` records no merge-in-progress state (there is no `MERGE_HEAD`), so when the result has conflicts the porcelain must materialize the markers and stop; recording the second parent of the eventual merge commit is the porcelain's job, not this engine's.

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

### The operation journal and `kit undo`

Recovering from a mistake is the third pain point kit sets out to fix, and it is fixed by making undo a first-class, discoverable operation instead of tribal knowledge spread across `reset --hard`, `reflog`, and `revert`.

Every history-changing operation appends a record to an **operation journal** at `.kit/journal`.
The journal is an append-only JSONL file - one record per line - and it is ordinary mutable metadata, not a content-addressed object, so it does not owe anything to the object store's text aesthetic.
Each record carries a monotonic sequence number, an `op` discriminator (`commit`, `merge`, `undo`, `redo`, `branch-delete`), a timestamp, a one-line human summary, and the list of reference transitions it made.
A transition names a ref and its old and new value; an empty old value means the ref did not exist (an unborn branch) and an empty new value means the ref was removed.
`op` is the extensibility hook: a future history-changing command adds a new value here rather than a new field, and the repository's existing format version covers the record shape.

`kit undo` reverses the most recent operation that has not already been undone.
It restores each ref the operation changed to its prior value, deleting the ref when the operation had created it (so undoing the first commit on a branch returns that branch to its unborn state).
Crucially, undo never touches the working tree.
This is what makes it safe where git's `reset --hard` is dangerous: undoing a commit only moves a branch pointer, and your files are still exactly the snapshot the commit recorded, so undo cannot lose work.

Before it reverses anything, undo checks that every ref it is about to move still holds the value the operation left.
If a ref has moved since - a newer commit, a manual edit - reversing to the old value would silently discard that newer work, so undo refuses and explains instead.

Undo is itself recorded as a journal record that references the operation it reversed, so a second consecutive `kit undo` reverses the *previous* commit rather than redoing the first undo: undo walks backward through history.

The ordering is chosen so the journal never lies: `kit commit` advances the branch ref first and appends the journal record second.
Because the commit is already valid once the ref has moved, a failed journal write is reported as a warning rather than failing the commit - the only cost is that that one commit is invisible to `kit undo`.

#### Redoing an undo

`kit redo` completes the pair: it re-applies the forward operation reversed by the most recent undo, and like undo it only moves references and never touches the working tree, so it cannot lose work either.
Redo unwinds the undo stack last-in-first-out - after undoing two commits, the first redo re-applies the more recently undone one - and refuses (as undo does) if a ref has moved off the value the undo left it at.

The single non-obvious decision is how redo composes with the backward-walk `Target` without a second bookkeeping model.
The `journal.Undone` set is now *net*: an undo adds the forward seq it reversed, and a later redo removes it again, so a seq undone and then redone counts as live once more.
A redo therefore does not need to be a distinct undo target - it simply makes its forward operation live again, and that operation becomes the next `kit undo` target through the ordinary walk.
This is why `undo -> redo -> undo` re-undoes the operation, while `undo -> redo -> commit -> undo` reverses the *new* commit instead: undo always re-targets the most recent live forward operation, never a rigid one-shot redo.
`RedoTarget` picks the operation to re-apply as the one reversed by the most recent undo still in effect (the most recently undone), giving the last-in-first-out order for free.

One known rough edge, left as is because it is safe and honest: if you commit *after* an undo, that commit occupies the slot redo would re-apply into, so `kit redo` refuses with "the ref has moved" rather than a dedicated "nothing to redo (a commit intervened)" message.
Refusing protects the intervening commit; a friendlier message is a future refinement, not a correctness gap.

#### Browsing the journal

`kit journal` prints the operation log newest first - kit's honest, readable answer to git's obscure `reflog`.
It shows *every* record, including the undos and redos themselves, because the journal is a literal append-only history and hiding entries is exactly what makes the reflog hard to trust.
Each line carries the sequence number, timestamp, and human summary; the entry a fresh `kit undo` would reverse is marked, and entries that have already been undone are labelled.

The load-bearing property is that the "next undo" marker and the "undone" labels are computed by the *same* functions `kit undo` consults - `journal.Target` and the `journal.Undone` set it is built on - not by a parallel walk in the command.
This is the iteration-4 lesson (never let two code paths compute the same fact) applied to the journal: if the view reimplemented the newest-not-undone walk, it could eventually point at a different entry than undo actually reverses.
Because `Target` is defined in terms of `Undone`, the marker and the labels share one source of truth, and a test asserts the entry `kit journal` marks equals `journal.Target`'s result and is the entry undo then reverses.

## Repository layout

`kit init` creates a `.kit/` directory:

```
.kit/
  objects/            content-addressable object store (sharded)
  refs/
    heads/            branch references
  HEAD                the checked-out branch, e.g. "ref: refs/heads/main"
  config              format version and repository settings
  journal             append-only log of history-changing operations (kit undo)
```

The default branch is `main`.

## Code layout

kit is written in Go and ships as a single static binary.

```
main.go                  thin entry point
internal/cli/            command registry, dispatch, and each command
internal/repo/           repository layout, init, discovery, and references
internal/objects/        content-addressable object store and object codecs
internal/worktree/       snapshotting the working tree, and comparable manifests
internal/sig/            the author/committer signature format (who and when)
internal/journal/        the append-only operation journal kit undo reverses and kit journal browses
internal/history/        commit-graph traversal (ancestry queries, e.g. fast-forward detection)
docs/DESIGN.md           this document
```

Commands are values in a single registry and receive an `Env` (stdout, stderr, working directory), so the whole CLI is deterministic and testable without touching real process state.

## Roadmap

Implemented:

- `init`, `hash-object`, `cat-object` (the object store made real).
- The `tree` and `commit` object codecs and the reference primitives (read/update refs, resolve `HEAD`) - the data model a commit is built from.
- `kit commit`: the index-free working-tree walk plus the porcelain that writes a commit and advances the current branch.
- `kit log`: walks the first-parent chain from `HEAD`, newest first, printing each commit with its author and date. The author/committer line format lives in one place (`internal/sig`), so what a commit writes is exactly what the log parses back.
- The operation journal (`internal/journal`) and `kit undo`: every commit records the ref move it made, and `kit undo` safely reverses the most recent operation - moving a branch pointer back without ever touching the working tree, and refusing when a ref has moved out from under the journaled op.
- `kit status`: a single list of what differs between the working tree and the last commit (`new`, `modified`, `deleted`), not git's staged/unstaged/untracked split. It is built on two comparable *manifests* - a flat `path -> {mode, id}` view. `worktree.Scan` produces one from the working tree (read-only: it computes ids without writing), and `worktree.TreeManifest` produces one from a committed tree. `Scan` is the read-only twin of `Snapshot` and shares its skip rules, and a pinned invariant test asserts `Scan` and `Snapshot` agree - so status can never claim a file that a commit would not capture, or vice versa.
- `kit diff`: the content of each change status reports, rendered as a unified diff. It reuses the very same `committedManifest`/`diffManifests` comparison status does, so the two commands can never disagree about which files changed (a first-class test asserts the set of paths `diff` prints a section for equals status's change set). The line differ lives in its own package, `internal/textdiff`, implementing Myers' O(ND) algorithm; its correctness is guarded not by a pinned output (which would be circular for a diff algorithm) but by a property test asserting the edit script reconstructs both inputs, over thousands of generated pairs. Added and deleted files diff against `/dev/null`, a mode-only change prints only its mode lines, and a binary file (detected by a NUL byte) is reported without a body.
- `kit branch`: lists branches or creates one (never switches), the first of the distinct branch/switch/restore commands that replace git's overloaded `checkout`. `internal/repo` owns the ref-facing primitives - `ListBranches` (a recursive, dot-file-skipping walk of `refs/heads`), `ValidBranchName` (the traversal-proof validator), and `BranchRef` - and the porcelain adds the friendlier behavior: showing an unborn current branch git would hide, and refusing to create a branch before the first commit. Branch creation is intentionally left out of the operation journal (see *Branching* above).
- `kit switch`: moves onto an existing branch, the second of those commands. It materializes the branch's snapshot into the working tree via `worktree.Checkout` (write differing files, delete removed ones, prune emptied directories) and points `HEAD` at the branch with `repo.SetHeadBranch`. It refuses when the working tree has uncommitted changes - kit's `undo`-style safety property applied to files - leaving the working tree and `HEAD` untouched, and it is not journaled (see *Switching branches* above).
- `kit branch -d`: deletes a branch, journaled so `kit undo` restores it at exactly the commit it held - kit's answer to git's lossy `-d`/`-D` split and reflog recovery. It refuses to delete the current branch, and, uniquely among journaled operations, writes its journal entry *before* removing the ref and aborts if that write fails, because the branch's recoverability lives entirely in that entry (see *Deleting a branch, safely* above).
- `kit journal`: a read-only browser for the operation log, newest first - kit's honest answer to git's `reflog`. It shows every recorded operation (including undos), marks the entry a fresh `kit undo` would reverse, and labels already-undone entries. The marker and labels are driven by the same `journal.Target`/`journal.Undone` functions undo consults, so the view can never disagree with what undo does (see *Browsing the journal* above).
- `kit redo`: re-applies the forward operation the most recent undo reversed, completing the undo/redo pair - moving a branch pointer without touching the working tree, and refusing when a ref has moved. It needs no separate bookkeeping model: `journal.Undone` became *net* (an undo adds a seq, a redo removes it), so a redone operation is simply live again and re-targeted by the ordinary `kit undo` walk (see *Redoing an undo* above).
- `kit merge` (fast-forward and up-to-date): joins another branch into the current one. It reads the commit graph through `history.IsAncestor` (a DAG-correct ancestry walk) to classify the merge: already-up-to-date is a no-op, a fast-forward advances the current branch and materializes its snapshot (refusing a dirty tree like `kit switch`), and a genuine divergence is refused because the three-way merge porcelain is still on the roadmap. Unlike `kit switch`, a fast-forward is journaled - it advances the current branch's tip, a history change of the same kind as a commit - so `kit undo` reverses it by moving the ref back without touching the working tree (see *Merging branches* above).
- The three-way merge engine (`internal/merge`): `Merge3` performs the classic diff3 line-level reconciliation of one file's three versions (base, ours, theirs), and `Result.Render` renders git-style conflict markers with caller-supplied labels. It is a pure, structured-output function built ahead of the diverged-merge porcelain, guarded by a reconstruction property test (when one side is unchanged, the merge reproduces the other exactly) and a symmetry property (see *The three-way merge engine* above).
- The tree-level merge (`worktree.MergeManifests`): the layer between the commit graph and the content engine. Given the base/ours/theirs `Manifest`s it reconciles a whole tree path by path - taking a one-sided change, routing a both-modified text file through `merge.Merge3` and a both-modified binary to a whole-file conflict, surfacing modify/delete and mode disagreements as conflicts - and returns a directly checkout-able merged manifest plus the sorted conflicting paths. It takes a single base and records no merge-in-progress state, leaving criss-cross base reduction and the second merge parent to the porcelain (see *The tree-level merge* above).
- `worktree.WriteManifest`: the inverse of `TreeManifest`, turning a flat `Manifest` back into nested tree objects and returning the root tree id - the primitive that lets the merge porcelain record its merged manifest as the tree of a two-parent commit. A pinned invariant asserts it builds byte-identical trees to `Snapshot`'s own walk, so a merge commit's tree and a normal commit's tree are constructed the same way (see *The tree-level merge* above).

### Diff is byte-consistent with status by construction

A subtle trap in any diff porcelain is that its notion of "shows a change" can drift from status's notion of "is changed" - e.g. status flags a file whose blob id differs, but the differ decides there is nothing visible to show.
kit avoids this by feeding the differ *physical lines that retain their trailing newline*: two files tokenize to the same line sequence exactly when their bytes are identical, which is exactly when their blob ids (and so status's verdict) are identical.
Adding or removing a final newline is therefore a real, visible change, not a silent disagreement.
The "no newline at end of file" marker is a rendering detail applied after the comparison, so it never influences what counts as a change.

Next, in dependency order:

1. The three-way case of `kit merge` (joining two *diverged* branches into a merge commit, which the multi-parent commit format already anticipates). Everything below the porcelain is now in place: fast-forward and up-to-date merges are done; the merge base is found by `history.MergeBase` (the best common ancestor(s): the maximal common ancestors, git's definition - a single point for a clean divergence, more than one for a criss-cross, and an empty result, distinct from up-to-date, when two branches share no history); the per-file content merge is done by `internal/merge` (diff3, with conflict-marker rendering); the *tree-level* merge that reconciles the two branches' manifests against the base is done by `worktree.MergeManifests` (per-path add/delete/modify and mode, routing both-modified text through `merge.Merge3` and both-modified binaries to a whole-file conflict, returning a directly checkout-able merged manifest plus the conflicting paths); and turning that merged manifest into the merge commit's tree is done by `worktree.WriteManifest`, the inverse of `TreeManifest`, proven by a pinned invariant to build byte-identical trees to `Snapshot`. What remains is the porcelain that drives them: on a genuine divergence, build the base/ours/theirs manifests, call `MergeManifests`, materialize its manifest with `Checkout`, and then - if there were no conflicts - `WriteManifest` the merged manifest and write the two-parent merge commit from that tree, or otherwise write the conflict markers and stop (kit has no index to record mid-merge state). Three porcelain wrinkles the engines deliberately left open: a criss-cross history yields more than one merge base, so those must first be reduced to one synthetic base (git's recursive-merge approach merges the bases themselves) before calling `MergeManifests`, which takes a single base; a file/directory conflict that exists only in the union of both branches' adds (one adds `a`, the other adds `a/b`) is not caught by `MergeManifests` and would make `WriteManifest` fail, so the porcelain must detect it as a conflict first; and because kit records no `MERGE_HEAD`, the porcelain must own how a conflicted merge is finished so the resolving commit still gets its second parent.
2. Selective commits (`kit commit <paths>`) and a path-scoped `kit diff <paths>`, committing on a detached `HEAD`, and symlinks as a first-class object kind.
3. A `.kitignore` mechanism so build artifacts do not clutter `kit status` and `kit diff`.
4. A directory/file-conflict guard at branch creation (matching git), so `feature` and `feature/login` cannot be attempted at once and restoring a deleted branch never hits a cryptic namespace-conflict error.
