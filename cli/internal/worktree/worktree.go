// Package worktree gives each run of the loop a git worktree of its own, so
// two changes are implemented at the same time without touching each other
// (0002, D14/D22), and lands an accepted one on the base branch: rebased on
// it, in the order the changes depend on each other, by fast-forward only —
// never a merge commit, never a push.
package worktree

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/contract"
)

// EnvDir names the folder worktrees are made in, over the user's cache.
const EnvDir = "GOFI_WORKTREES"

// Location is where a run's worktree lives: outside the project, in the
// user's cache — gofi/worktrees/<project>-<hash>/<run>. Never under the
// project root: an agent working in a folder inside the project reads the
// project's own instructions from the folders above it and, seeing the
// person's tree, writes there.
func Location(root, run string) string {
	base := os.Getenv(EnvDir)
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			cache = os.TempDir()
		}
		base = filepath.Join(cache, "gofi", "worktrees")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	sum := sha1.Sum([]byte(abs))
	return filepath.Join(base, filepath.Base(abs)+"-"+hex.EncodeToString(sum[:])[:10], run)
}

// shared are the ignored folders a worktree links to the project's instead of
// copying: read by the build and the agents, written by no run.
var shared = []string{".gofi/gofi-sdk-go", ".gofi/gofi-sdk-ts", ".gofi/cache"}

// copied are the ignored files and folders a worktree starts from a copy of:
// each run writes its own. The code graph is versioned, so the worktree has
// it from the commit; only the parts of the index git ignores are copied.
var copied = []string{".gofi/index/docs", ".gofi/index/manifest.json", ".gofi/installed.yaml", ".gofi/installed-files.yaml", ".env"}

// Tree is one run's worktree.
type Tree struct {
	Root   string // the project root, where the base branch is checked out
	Dir    string // the worktree
	Branch string // gofi/<change>
	Base   string // the branch it lands on
	// Derived says a path is generated from the rest of the tree — an index,
	// a graph. Two runs side by side both rewrite such a file; a rebase that
	// conflicts only on derived files takes the base's and lets Regenerate
	// write them again from the code they both changed.
	Derived    func(path string) bool
	Regenerate func(ctx context.Context, dir string) error
	// Recheck says whether the branch, on the base as it is, is good to
	// land: two changes each green alone may break the base together (0004,
	// O10). Nil, it lands with no check.
	Recheck func(ctx context.Context) error
	// OnMoved hears the files either side changed when the branch goes on a
	// base that moved since it was checked — before the rebase, to keep it: a
	// landing cut after the rebase, taken up again, finds a branch that looks
	// as if its base never moved.
	OnMoved func(files []string)
	// share are the project's own ignored folders linked too — the
	// dependencies a build needs, node_modules — besides gofi's.
	share []string
}

// ErrNotCommitted is a change the worktree would not see: a worktree starts
// from the commit, not from the files on disk.
var ErrNotCommitted = errors.New("not committed")

// Prepare creates the worktree of a run on a new branch gofi/<change> — or
// gofi/<change>-<n> when that one is taken — from the
// base branch's head, or reopens it when the run is resumed. The change, and
// the project's gofi files, must be committed: what is only on disk is not in
// the worktree.
func Prepare(ctx context.Context, root, run, change string, share ...string) (*Tree, error) {
	base, err := git(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("the project has no branch checked out: %w", err)
	}
	t := &Tree{Root: root, Dir: Location(root, run), Branch: "gofi/" + change, Base: base, share: share}
	if _, err := os.Stat(t.Dir); err == nil {
		if b, err := git(ctx, t.Dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
			t.Branch = b
		}
		return t, nil
	}
	// A change run again after an impasse: the first run's branch keeps its
	// work, and this one gets a branch of its own.
	t.Branch = FreeBranch(ctx, root, t.Branch)
	if err := Ready(ctx, root, change); err != nil {
		return nil, err
	}
	if _, err := git(ctx, root, "worktree", "add", "-b", t.Branch, t.Dir, "HEAD"); err != nil {
		return nil, fmt.Errorf("git worktree add %s: %w", t.Branch, err)
	}
	if err := t.furnish(ctx); err != nil {
		_ = t.Discard(ctx)
		return nil, fmt.Errorf("furnish the worktree of %s: %w", run, err)
	}
	return t, nil
}

// Scratch is a worktree of the project's head on a branch of its own, for
// work that never lands — a benchmark's project: it starts from the head as
// it is committed, with the project's ignored files linked or copied as a
// run's worktree has them.
func Scratch(ctx context.Context, root, name string) (*Tree, error) {
	base, err := git(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("the project has no branch checked out: %w", err)
	}
	t := &Tree{Root: root, Dir: Location(root, name), Branch: FreeBranch(ctx, root, "gofi/"+name), Base: base}
	if _, err := git(ctx, root, "worktree", "add", "-b", t.Branch, t.Dir, "HEAD"); err != nil {
		return nil, fmt.Errorf("git worktree add %s: %w", t.Branch, err)
	}
	if err := t.furnish(ctx); err != nil {
		_ = t.Discard(ctx)
		return nil, fmt.Errorf("furnish the worktree of %s: %w", name, err)
	}
	return t, nil
}

// furnish gives a new worktree the project's ignored files: the shared ones
// linked, the rest copied. A path the project versions instead came with the
// checkout, and the commit is what the run starts from: linking over it fails,
// and copying over it carries the person's uncommitted edits into the run.
func (t *Tree) furnish(ctx context.Context) error {
	root := t.Root
	for _, p := range append(slices.Clone(shared), t.share...) {
		src := filepath.Join(root, filepath.FromSlash(p))
		if _, err := os.Stat(src); err != nil || t.versioned(ctx, p) {
			continue
		}
		dst := filepath.Join(t.Dir, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.Symlink(src, dst); err != nil {
			return err
		}
	}
	if err := t.exclude(ctx, t.share); err != nil {
		return err
	}
	for _, p := range copied {
		if t.versioned(ctx, p) {
			continue
		}
		if err := copyTree(filepath.Join(root, filepath.FromSlash(p)), filepath.Join(t.Dir, filepath.FromSlash(p))); err != nil {
			return err
		}
	}
	return nil
}

// exclude keeps the links git would see as new files out of the run's
// commit: an ignore rule with a trailing slash matches a folder, and a link
// is not one. They go in the repository's info/exclude, which is never
// versioned and names folders the project ignores anyway.
func (t *Tree) exclude(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	p, err := git(ctx, t.Dir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(t.Dir, p)
	}
	have, _ := os.ReadFile(p)
	lines := strings.Split(string(have), "\n")
	var add []string
	for _, s := range paths {
		rule := "/" + strings.TrimPrefix(filepath.ToSlash(s), "/")
		if !slices.Contains(lines, rule) {
			add = append(add, rule)
		}
	}
	if len(add) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	prefix := ""
	if len(have) > 0 && !strings.HasSuffix(string(have), "\n") {
		prefix = "\n"
	}
	_, err = f.WriteString(prefix + strings.Join(add, "\n") + "\n")
	return err
}

// versioned reports whether the commit the worktree was checked out from has
// any file under p.
func (t *Tree) versioned(ctx context.Context, p string) bool {
	out, err := git(ctx, t.Dir, "ls-files", "--", p)
	return err == nil && out != ""
}

// Discard removes a scratch worktree and its branch, landed or not.
func (t *Tree) Discard(ctx context.Context) error {
	if _, err := git(ctx, t.Root, "worktree", "remove", "--force", t.Dir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(t.Dir))
	_, err := git(ctx, t.Root, "branch", "--quiet", "-D", t.Branch)
	return err
}

// Ready reports whether a change can run in a worktree: it, and the
// project's configuration, are committed as they are on disk.
func Ready(ctx context.Context, root, change string) error {
	dir, ok := contract.FindChange(root, change)
	if !ok {
		return fmt.Errorf("change %s: in no changes/ folder of the project — gofi change list", change)
	}
	for _, p := range []string{".gofi.yaml", dir} {
		if out, _ := git(ctx, root, "ls-files", "--", p); out == "" {
			return fmt.Errorf("%s: %w — commit it before a run in a worktree", p, ErrNotCommitted)
		}
		if _, err := git(ctx, root, "diff", "--quiet", "HEAD", "--", p); err != nil {
			return fmt.Errorf("%s has changes after the last commit: %w", p, ErrNotCommitted)
		}
	}
	return nil
}

// CommitChanges has git hold the folders of these changes as they are on disk,
// so a run in a worktree starts from the contract the person approved: one
// commit on the current branch, of those folders alone — what else is edited
// or staged stays as it was. It reports whether there was anything to commit;
// a project in no repository has nothing, and Prepare says so.
func CommitChanges(ctx context.Context, root, message string, changes ...string) (bool, error) {
	if _, err := git(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return false, nil
	}
	var dirs []string
	for _, c := range changes {
		if dir, ok := contract.FindChange(root, c); ok {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return false, nil
	}
	out, err := git(ctx, root, append([]string{"status", "--porcelain", "--untracked-files=all", "--"}, dirs...)...)
	if err != nil || out == "" {
		return false, err
	}
	if _, err := git(ctx, root, append([]string{"add", "-A", "--"}, dirs...)...); err != nil {
		return false, err
	}
	if _, err := git(ctx, root, append([]string{"commit", "--quiet", "--only", "-m", message, "--"}, dirs...)...); err != nil {
		return false, err
	}
	return true, nil
}

// Commit records what the run changed on its branch, the derived files
// written again first so the commit holds the index of its own code. Nothing
// to commit is not an error: a change can be accepted with no file touched.
func (t *Tree) Commit(ctx context.Context, message string) error {
	if t.Regenerate != nil {
		if err := t.Regenerate(ctx, t.Dir); err != nil {
			return fmt.Errorf("regenerate the derived files: %w", err)
		}
	}
	if _, err := git(ctx, t.Dir, "add", "-A"); err != nil {
		return err
	}
	if _, err := git(ctx, t.Dir, "diff", "--cached", "--quiet"); err == nil {
		return nil
	}
	_, err := git(ctx, t.Dir, "commit", "--quiet", "-m", message)
	return err
}

// Ahead reports whether the branch already has commits the base does not.
func (t *Tree) Ahead(ctx context.Context) bool {
	n, err := git(ctx, t.Dir, "rev-list", "--count", t.Base+".."+t.Branch)
	return err == nil && n != "0"
}

// Why a branch cannot land yet. Each is a wait, not a failure: the caller
// tries again until it can, or gives up.
var (
	ErrDirty = errors.New("the base branch's tree has uncommitted changes")
	ErrMoved = errors.New("the project is no longer on the base branch")
	// ErrRaced is the base moving between the rebase and the fast-forward:
	// another run landed first, and this one rebases again.
	ErrRaced    = errors.New("the base branch moved while landing")
	ErrConflict = errors.New("the change conflicts with the base branch")
	// ErrBroken is a branch that applies to the base and no longer passes on
	// it.
	ErrBroken = errors.New("the change does not pass on the base branch as it is now")
)

// Land rebases the branch on the base branch and fast-forwards the base to
// it. It refuses while the project's tree has uncommitted changes to tracked
// files or is on another branch — the person's work is never touched — and a
// rebase that conflicts is undone, the branch left as it was. What a base that
// moved may have broken is checked (Recheck) between the rebase and the
// landing.
func (t *Tree) Land(ctx context.Context) error {
	if head, _ := git(ctx, t.Root, "symbolic-ref", "--quiet", "--short", "HEAD"); head != t.Base {
		return ErrMoved
	}
	if err := t.cleanBase(ctx); err != nil {
		return err
	}
	forked := func() string { at, _ := git(ctx, t.Dir, "merge-base", t.Base, t.Branch); return at }
	from := forked()
	head, _ := git(ctx, t.Dir, "rev-parse", t.Base)
	t.moved(ctx, from, head)
	if err := t.rebase(ctx); err != nil {
		_, _ = git(ctx, t.Dir, "rebase", "--abort")
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	// The base may have moved once more while the branch was replayed.
	t.moved(ctx, head, forked())
	if t.Recheck != nil {
		if err := t.Recheck(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: %v", ErrBroken, err)
		}
	}
	if _, err := git(ctx, t.Root, "merge", "--quiet", "--ff-only", t.Branch); err != nil {
		return fmt.Errorf("%w: %v", ErrRaced, err)
	}
	return nil
}

// moved tells OnMoved what the base changed between two commits, and what
// the branch does, when they are not the same one.
func (t *Tree) moved(ctx context.Context, from, to string) {
	if t.OnMoved == nil || from == "" || to == "" || from == to {
		return
	}
	theirs, _ := git(ctx, t.Dir, "diff", "--name-only", from, to)
	mine, _ := git(ctx, t.Dir, "diff", "--name-only", t.Base+"..."+t.Branch)
	t.OnMoved(append(strings.Fields(theirs), strings.Fields(mine)...))
}

// cleanBase refuses a base with the person's work in its tree. Derived files
// are nobody's work — running the index rewrites them — so they go back to
// the commit, and the landing regenerates them if it must.
func (t *Tree) cleanBase(ctx context.Context) error {
	if out, _ := git(ctx, t.Root, "status", "--porcelain", "--untracked-files=no"); out == "" {
		return nil
	}
	if t.Derived == nil {
		return ErrDirty
	}
	out, err := git(ctx, t.Root, "diff", "--name-only", "HEAD")
	files := strings.Fields(out)
	if err != nil || len(files) == 0 || slices.ContainsFunc(files, func(p string) bool { return !t.Derived(p) }) {
		return ErrDirty
	}
	if _, err := git(ctx, t.Root, append([]string{"checkout", "HEAD", "--"}, files...)...); err != nil {
		return fmt.Errorf("restore derived files: %w", err)
	}
	return nil
}

// BaseMoved says how many commits entered the base since the run branched,
// and the files both sides changed, derived ones aside: what may conflict.
func (t *Tree) BaseMoved(ctx context.Context) (commits int, overlap []string) {
	mb, err := git(ctx, t.Root, "merge-base", t.Base, t.Branch)
	if err != nil {
		return 0, nil
	}
	n, err := git(ctx, t.Root, "rev-list", "--count", mb+".."+t.Base)
	if err != nil {
		return 0, nil
	}
	commits, _ = strconv.Atoi(strings.TrimSpace(n))
	if commits == 0 {
		return 0, nil
	}
	base, _ := git(ctx, t.Root, "diff", "--name-only", mb, t.Base)
	mine, _ := git(ctx, t.Root, "diff", "--name-only", mb, t.Branch)
	changed := strings.Fields(mine)
	for _, p := range strings.Fields(base) {
		if slices.Contains(changed, p) && (t.Derived == nil || !t.Derived(p)) {
			overlap = append(overlap, p)
		}
	}
	return commits, overlap
}

// Integrated reports whether the base holds the branch: what a landing done
// by hand leaves.
func Integrated(ctx context.Context, root, base, branch string) bool {
	_, err := git(ctx, root, "merge-base", "--is-ancestor", branch, base)
	return err == nil
}

// rebase replays the branch on the base. Each commit that stops on
// conflicts in derived files only is taken with the base's version of them,
// and once the branch is replayed they are generated again and committed.
// A conflict in anything else is the person's: an error, the rebase left for
// Land to abort.
func (t *Tree) rebase(ctx context.Context) error {
	_, err := git(ctx, t.Dir, "rebase", "--quiet", t.Base)
	regenerate := false
	for err != nil {
		out, _ := git(ctx, t.Dir, "diff", "--name-only", "--diff-filter=U")
		conflicted := strings.Fields(out)
		if len(conflicted) == 0 || t.Derived == nil || t.Regenerate == nil {
			return err
		}
		var real []string
		for _, p := range conflicted {
			if !t.Derived(p) {
				real = append(real, p)
			}
		}
		if len(real) > 0 {
			return errors.New(strings.Join(real, ", "))
		}
		// In a rebase, "ours" is the base the commit is replayed on: its
		// version is taken, and a derived file the base does not have is
		// removed. Regenerate writes what should be there at the end.
		for _, p := range conflicted {
			if _, e := git(ctx, t.Dir, "checkout", "--ours", "--", p); e == nil {
				_, e = git(ctx, t.Dir, "add", "--", p)
				if e != nil {
					return e
				}
				continue
			}
			if _, e := git(ctx, t.Dir, "rm", "--quiet", "--force", "--", p); e != nil {
				return e
			}
		}
		regenerate = true
		_, err = gitEnv(ctx, t.Dir, []string{"GIT_EDITOR=true"}, "rebase", "--continue")
	}
	if !regenerate {
		return nil
	}
	return t.Commit(ctx, "chore: regenerate the indexes after rebasing on "+t.Base)
}

// Landed reports whether the base branch holds a change already: its
// archive — changes/archive/<date>-<change>/, in the context's folder or in
// specs/ — is on the branch. It is what a change that depends on another
// waits for.
func Landed(ctx context.Context, root, base, change string) bool {
	out, err := git(ctx, root, "ls-tree", "-r", "-d", "--name-only", base, "--", "specs")
	if err != nil {
		return false
	}
	for _, name := range strings.Split(out, "\n") {
		dir, leaf := path.Split(name)
		if strings.HasSuffix(dir, contract.ChangesDir+"/"+contract.ArchiveDir+"/") && strings.HasSuffix(leaf, "-"+change) {
			return true
		}
	}
	return false
}

// Retire ends the checkout of a run that will not land: what its tree holds
// uncommitted is committed on its branch, the checkout is removed, and the
// branch is kept only when it has commits the base does not. kept reports
// whether the branch stayed.
func (t *Tree) Retire(ctx context.Context, message string) (kept bool, err error) {
	if _, err := os.Stat(t.Dir); err == nil {
		if _, err := git(ctx, t.Dir, "add", "-A"); err != nil {
			return false, err
		}
		if _, err := git(ctx, t.Dir, "diff", "--cached", "--quiet"); err != nil {
			if _, err := git(ctx, t.Dir, "commit", "--quiet", "--no-verify", "-m", message); err != nil {
				return false, fmt.Errorf("commit the work of %s: %w", t.Branch, err)
			}
		}
		if _, err := git(ctx, t.Root, "worktree", "remove", "--force", t.Dir); err != nil {
			return false, err
		}
		_ = os.Remove(filepath.Dir(t.Dir))
	}
	_, _ = git(ctx, t.Root, "worktree", "prune")
	if t.Branch == "" {
		return false, nil
	}
	if t.Base != "" {
		if n, err := git(ctx, t.Root, "rev-list", "--count", t.Base+".."+t.Branch); err == nil && n == "0" {
			_, err := git(ctx, t.Root, "branch", "--quiet", "-D", t.Branch)
			return false, err
		}
	}
	return true, nil
}

// Trees lists the worktrees gofi made for the project's runs, as git knows
// them: each with its run's name as the last element of Dir, and the base the
// project has checked out now.
func Trees(ctx context.Context, root string) ([]*Tree, error) {
	out, err := git(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	base, _ := git(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	home := filepath.Dir(Location(root, "_"))
	var trees []*Tree
	var cur *Tree
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur = nil
			dir := strings.TrimPrefix(line, "worktree ")
			if filepath.Dir(dir) == home {
				cur = &Tree{Root: root, Dir: dir, Base: base}
				trees = append(trees, cur)
			}
		case cur != nil && strings.HasPrefix(line, "branch refs/heads/"):
			cur.Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	return trees, nil
}

// Remove deletes a landed run's worktree and its branch, which the base now
// holds.
func (t *Tree) Remove(ctx context.Context) error {
	if _, err := git(ctx, t.Root, "worktree", "remove", "--force", t.Dir); err != nil {
		return err
	}
	// The project's folder of worktrees goes with its last one.
	_ = os.Remove(filepath.Dir(t.Dir))
	_, err := git(ctx, t.Root, "branch", "--quiet", "-d", t.Branch)
	return err
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitEnv(ctx, dir, nil, args...)
}

// gitEnv runs git with the repository's hooks off. The project's hooks keep
// the graph current around a person's commits, checkouts and merges; inside
// the loop's own commit, rebase and fast-forward they would rewrite derived
// files mid-operation — a rebase aborted for "local changes", a base left
// dirty after landing. Here gofi regenerates the derived files itself.
//
// A command over the list of worktrees waits for the one under way, of this
// run or of another.
func gitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	if listsWorktrees(args) {
		release, err := lockWorktrees(ctx, dir)
		if err != nil {
			return "", err
		}
		defer release()
	}
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%s", msg)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// copyTree copies a file or a folder; one that does not exist is nothing to
// copy.
func copyTree(src, dst string) error {
	fi, err := os.Stat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return copyFile(src, dst, fi.Mode())
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(p, target, info.Mode())
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, mode.Perm())
}

// Committed is a file as dir's head has it, path relative to dir: nil when
// the head does not have the file. ok is false when there is no commit to
// read.
func Committed(ctx context.Context, dir, path string) (content []byte, ok bool) {
	if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return nil, false
	}
	out, err := git(ctx, dir, "show", "HEAD:./"+path)
	if err != nil {
		return nil, true
	}
	return []byte(out), true
}
