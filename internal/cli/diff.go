package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
	"github.com/openencrypt/kit/internal/textdiff"
	"github.com/openencrypt/kit/internal/worktree"
)

const diffUsage = "kit diff"

// diffContext is the number of unchanged lines shown around each change, matching
// the familiar unified-diff default.
const diffContext = 3

var diffCmd = &Command{
	Name:    "diff",
	Summary: "Show the content of changes since the last commit",
	Usage:   diffUsage,
	Run:     runDiff,
}

func runDiff(env *Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: %s", diffUsage)
	}

	l, err := repo.Discover(env.Wd)
	if err != nil {
		return err
	}
	store := objects.NewStore(l.ObjectsDir())

	// Compare the same two manifests kit status does, so diff shows exactly the
	// files status reports and nothing else. An unborn branch yields an empty
	// committed manifest, so every working-tree file diffs as newly added.
	committed, _, err := committedManifest(l, store)
	if err != nil {
		return err
	}
	working, _, err := worktree.Scan(l.Root)
	if err != nil {
		return err
	}

	changes := diffManifests(committed, working)
	if len(changes) == 0 {
		fmt.Fprintln(env.Stdout, "No changes since the last commit.")
		return nil
	}
	for _, c := range changes {
		if err := writeFileDiff(env, store, l.Root, c, committed, working); err != nil {
			return err
		}
	}
	return nil
}

// writeFileDiff renders one changed path as a unified diff. Old content comes
// from the committed blob; new content is read from the working tree (Scan
// computes ids without storing, so the bytes only live on disk).
func writeFileDiff(env *Env, store *objects.Store, root string, c change, committed, working worktree.Manifest) error {
	cm, haveOld := committed[c.path]
	wm, haveNew := working[c.path]

	var oldContent, newContent []byte
	if haveOld {
		b, err := readBlob(store, cm.ID)
		if err != nil {
			return err
		}
		oldContent = b
	}
	if haveNew {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.path)))
		if err != nil {
			return err
		}
		newContent = b
	}

	fmt.Fprintf(env.Stdout, "diff --kit a/%s b/%s\n", c.path, c.path)
	switch c.kind {
	case added:
		fmt.Fprintf(env.Stdout, "new file mode %s\n", wm.Mode)
	case deleted:
		fmt.Fprintf(env.Stdout, "deleted file mode %s\n", cm.Mode)
	case modified:
		if cm.Mode != wm.Mode {
			fmt.Fprintf(env.Stdout, "old mode %s\n", cm.Mode)
			fmt.Fprintf(env.Stdout, "new mode %s\n", wm.Mode)
		}
	}

	// A pure mode change (identical content) has no line diff to show; the mode
	// lines above already reported it.
	if haveOld && haveNew && cm.ID == wm.ID {
		return nil
	}

	oldName := devNullOr("a/", c.path, haveOld)
	newName := devNullOr("b/", c.path, haveNew)

	// A NUL byte on either side means the content is not text; a line diff would
	// be meaningless, so report the change without a body, as diff tools do.
	if isBinary(oldContent) || isBinary(newContent) {
		fmt.Fprintf(env.Stdout, "Binary files %s and %s differ\n", oldName, newName)
		return nil
	}

	fmt.Fprintf(env.Stdout, "--- %s\n", oldName)
	fmt.Fprintf(env.Stdout, "+++ %s\n", newName)
	for _, h := range textdiff.Unified(splitLines(oldContent), splitLines(newContent), diffContext) {
		writeHunk(env, h)
	}
	return nil
}

// writeHunk prints a single unified-diff hunk: the "@@" range header followed by
// each line prefixed with a space (context), '-' (removed), or '+' (added).
func writeHunk(env *Env, h textdiff.Hunk) {
	fmt.Fprintf(env.Stdout, "@@ -%s +%s @@\n", hunkRange(h.OldStart, h.OldCount), hunkRange(h.NewStart, h.NewCount))
	for _, op := range h.Ops {
		var prefix byte
		switch op.Kind {
		case textdiff.Delete:
			prefix = '-'
		case textdiff.Insert:
			prefix = '+'
		default:
			prefix = ' '
		}
		// splitLines carries the trailing newline in the token, so a line that
		// lacks one is a file with no final newline - flagged here rather than in
		// the token comparison, so it never affects what counts as a change.
		text := op.Text
		hasNewline := strings.HasSuffix(text, "\n")
		fmt.Fprintf(env.Stdout, "%c%s\n", prefix, strings.TrimSuffix(text, "\n"))
		if !hasNewline {
			fmt.Fprintln(env.Stdout, `\ No newline at end of file`)
		}
	}
}

// hunkRange formats one side of a hunk header. A single-line range omits the
// count, matching unified-diff convention (e.g. "-4" rather than "-4,1").
func hunkRange(start, count int) string {
	if count == 1 {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

// devNullOr returns "/dev/null" when the side is absent (an added or deleted
// file), otherwise the path under the given prefix ("a/" or "b/").
func devNullOr(prefix, path string, present bool) string {
	if !present {
		return "/dev/null"
	}
	return prefix + path
}

// isBinary reports whether content should be treated as binary: the presence of
// a NUL byte is the same cheap, reliable heuristic diff tools use.
func isBinary(content []byte) bool {
	return bytes.IndexByte(content, 0) >= 0
}

// splitLines breaks content into physical lines, each retaining its trailing
// newline. A final line without a newline is kept verbatim (no newline), so the
// tokens concatenate back to exactly content - which is what makes the diff agree
// byte-for-byte with the blob id, and thus with kit status.
func splitLines(content []byte) []string {
	s := string(content)
	if s == "" {
		return nil
	}
	var lines []string
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			lines = append(lines, s)
			return lines
		}
		lines = append(lines, s[:i+1])
		s = s[i+1:]
		if s == "" {
			return lines
		}
	}
}

// readBlob reads a stored object and asserts it is a blob, returning its content.
func readBlob(store *objects.Store, id string) ([]byte, error) {
	kind, content, err := store.Read(id)
	if err != nil {
		return nil, err
	}
	if kind != objects.KindBlob {
		return nil, fmt.Errorf("object %s is a %s, not a blob", id, kind)
	}
	return content, nil
}
