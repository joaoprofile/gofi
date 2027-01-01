package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Fork is a second tree of a run, for a writer that works beside another
// (0004, O8): it starts from the run's tree as it is, committed or not, and
// what is written in it is brought back file by file. It has no branch, and
// its commit is on none: nothing of it lands on its own.
type Fork struct {
	Work string // the run's tree
	Dir  string // the fork
	from string // the commit that holds Work as the fork started
}

// ErrNoFork is a tree that cannot be forked: the run goes on with one
// writer after another.
var ErrNoFork = errors.New("the tree cannot be forked")

// ForkSuffix ends the name of a fork's folder, after its run's.
const ForkSuffix = ".fork"

// NewFork forks the run's tree at work into dir, with its ignored files as a
// run's worktree has them, and share linked besides. needs are paths the fork
// is of no use without: one that git does not hold is ErrNoFork. A fork a
// killed run left at dir is taken away first.
func NewFork(ctx context.Context, work, dir string, needs []string, share ...string) (*Fork, error) {
	if prefix, err := git(ctx, work, "rev-parse", "--show-prefix"); err != nil || prefix != "" {
		return nil, fmt.Errorf("%w: %s is not the root of a git repository", ErrNoFork, work)
	}
	f := &Fork{Work: work, Dir: dir}
	commit, err := f.commitOf(ctx, work, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoFork, err)
	}
	f.from = commit
	for _, p := range needs {
		if out, err := git(ctx, work, "ls-tree", "--name-only", commit, "--", p); err != nil || out == "" {
			return nil, fmt.Errorf("%w: git does not hold %s", ErrNoFork, p)
		}
	}
	if _, err := os.Stat(dir); err == nil {
		f.Discard(ctx)
	}
	_, _ = git(ctx, work, "worktree", "prune")
	if _, err := git(ctx, work, "worktree", "add", "--quiet", "--detach", dir, commit); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoFork, err)
	}
	t := &Tree{Root: work, Dir: dir, share: share}
	if err := t.furnish(ctx); err != nil {
		f.Discard(ctx)
		return nil, fmt.Errorf("%w: %v", ErrNoFork, err)
	}
	return f, nil
}

// commitOf is a commit, on no branch, of the tree at dir as it is on disk —
// through an index of its own, copied from the tree's so that only what
// changed is read again. Nothing the person or the run staged is touched.
func (f *Fork) commitOf(ctx context.Context, dir, parent string) (string, error) {
	index, err := git(ctx, dir, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(index) {
		index = filepath.Join(dir, index)
	}
	tmp, err := os.CreateTemp("", "gofi-index-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	data, err := os.ReadFile(index)
	if err == nil {
		_, err = tmp.Write(data)
	}
	if cerr := tmp.Close(); err != nil || cerr != nil {
		return "", errors.Join(err, cerr)
	}
	env := []string{"GIT_INDEX_FILE=" + tmp.Name(),
		"GIT_AUTHOR_NAME=gofi", "GIT_AUTHOR_EMAIL=gofi@localhost", "GIT_COMMITTER_NAME=gofi", "GIT_COMMITTER_EMAIL=gofi@localhost"}
	if _, err := gitEnv(ctx, dir, env, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := gitEnv(ctx, dir, env, "write-tree")
	if err != nil {
		return "", err
	}
	return gitEnv(ctx, dir, env, "commit-tree", tree, "-p", parent, "-m", "gofi: fork")
}

// What Join does with a file the fork changed.
type Take int

const (
	// TakeMerge brings the file, merged with what the run's tree did to it.
	TakeMerge Take = iota
	// TakeOwn brings the file as the fork has it: it is the fork's to write.
	TakeOwn
	// TakeNone leaves the file out.
	TakeNone
)

// Join brings what the fork changed to the run's tree, each file as take
// says. It reports the files brought, and those both trees changed on the
// same lines: the run's version stays, or both sides' lines where union says
// the file is prose two writers add to.
func (f *Fork) Join(ctx context.Context, take func(string) Take, union func(string) bool) (brought, clashed []string, err error) {
	now, err := f.commitOf(ctx, f.Dir, f.from)
	if err != nil {
		return nil, nil, err
	}
	names, err := gitRaw(ctx, f.Work, "diff", "--name-only", "--no-renames", "-z", f.from, now)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range strings.Split(string(names), "\x00") {
		if p == "" {
			continue
		}
		how := take(p)
		if how == TakeNone {
			continue
		}
		clash, err := f.bring(ctx, p, how, union(p))
		if err != nil {
			return brought, clashed, fmt.Errorf("%s: %w", p, err)
		}
		if clash {
			clashed = append(clashed, p)
			continue
		}
		brought = append(brought, p)
	}
	return brought, clashed, nil
}

// bring writes one file of the fork to the run's tree.
func (f *Fork) bring(ctx context.Context, p string, how Take, union bool) (clash bool, err error) {
	src, dst := filepath.Join(f.Dir, filepath.FromSlash(p)), filepath.Join(f.Work, filepath.FromSlash(p))
	info, err := os.Lstat(src)
	gone := errors.Is(err, fs.ErrNotExist)
	if err != nil && !gone {
		return false, err
	}
	if how == TakeMerge {
		base, berr := gitRaw(ctx, f.Work, "show", f.from+":"+p)
		ours, oerr := os.ReadFile(dst)
		if untouched := (berr != nil) == (oerr != nil) && bytes.Equal(base, ours); !untouched {
			if gone || oerr != nil || !info.Mode().IsRegular() {
				return true, nil // one side removed what the other changed
			}
			theirs, err := os.ReadFile(src)
			if err != nil {
				return false, err
			}
			if bytes.Equal(ours, theirs) {
				return false, nil
			}
			merged, ok, err := merge(ctx, ours, base, theirs, union)
			if err != nil || !ok {
				return true, err
			}
			return false, os.WriteFile(dst, merged, info.Mode().Perm())
		}
	}
	if gone {
		if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		return false, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return false, err
		}
		_ = os.Remove(dst)
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		return false, os.Symlink(target, dst)
	}
	if info.IsDir() {
		return false, nil // a repository inside the tree: not the run's work
	}
	return false, copyFile(src, dst, info.Mode())
}

// merge is the three-way merge of one file. ok is false when both sides
// changed the same lines; with union, the frontmatter is ours and the body
// keeps the lines of both.
func merge(ctx context.Context, ours, base, theirs []byte, union bool) (out []byte, ok bool, err error) {
	out, ok, err = mergeFile(ctx, ours, base, theirs)
	if ok || err != nil || !union {
		return out, ok, err
	}
	head, body := frontmatter(ours)
	_, baseBody := frontmatter(base)
	_, theirBody := frontmatter(theirs)
	out, _, err = mergeFile(ctx, body, baseBody, theirBody, "--union")
	return append(bytes.Clone(head), out...), err == nil, err
}

func mergeFile(ctx context.Context, ours, base, theirs []byte, args ...string) ([]byte, bool, error) {
	dir, err := os.MkdirTemp("", "gofi-merge-*")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	call := append([]string{"merge-file", "-p", "-q"}, args...)
	for i, b := range [][]byte{ours, base, theirs} {
		p := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return nil, false, err
		}
		call = append(call, p)
	}
	cmd := exec.CommandContext(ctx, "git", call...)
	cmd.Dir = dir
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		// The number of conflicts; 128 and above, a file it does not merge.
		return nil, false, nil
	}
	return out, err == nil, err
}

// frontmatter splits a document into its frontmatter, fences included, and
// the rest.
func frontmatter(doc []byte) (head, body []byte) {
	if !bytes.HasPrefix(doc, []byte("---\n")) {
		return nil, doc
	}
	end := bytes.Index(doc[4:], []byte("\n---\n"))
	if end < 0 {
		return nil, doc
	}
	cut := 4 + end + len("\n---\n")
	return doc[:cut], doc[cut:]
}

// Discard removes the fork: what was worth keeping was joined.
func (f *Fork) Discard(ctx context.Context) {
	if _, err := git(ctx, f.Work, "worktree", "remove", "--force", f.Dir); err != nil {
		_ = os.RemoveAll(f.Dir)
		_, _ = git(ctx, f.Work, "worktree", "prune")
	}
	_ = os.Remove(filepath.Dir(f.Dir))
}

// gitRaw is git's output as it is, for a file's content or a list.
func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd.Output()
}
