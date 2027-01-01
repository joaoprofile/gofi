package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Carry applies to dir's tree what a branch holds beyond the commit it
// shares with dir's head — the work a run kept, for the run that takes it up
// (0004, §2.5) —, the paths skip names aside. It is all or nothing, and
// touches neither the index nor any commit: the files are written as a turn
// would have written them. It reports the files it wrote; none, when the
// branch holds nothing. ErrConflict when the work no longer applies — the
// base moved under it —, the tree left as it was.
func Carry(ctx context.Context, dir, branch string, skip func(string) bool) ([]string, error) {
	base, err := git(ctx, dir, "merge-base", "HEAD", branch)
	if err != nil {
		return nil, fmt.Errorf("the branch %s: %w", branch, err)
	}
	names, err := git(ctx, dir, "diff", "--name-only", "--no-renames", base, branch)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(names, "\n") {
		if p != "" && (skip == nil || !skip(p)) {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	args := append([]string{"-c", "core.hooksPath=" + os.DevNull, "diff", "--binary", "--no-renames", base, branch, "--"}, paths...)
	diff := exec.CommandContext(ctx, "git", args...)
	diff.Dir = dir
	patch, err := diff.Output()
	if err != nil {
		return nil, fmt.Errorf("the work of %s: %w", branch, err)
	}
	apply := exec.CommandContext(ctx, "git", "apply", "--whitespace=nowarn", "-")
	apply.Dir = dir
	apply.Stdin = bytes.NewReader(patch)
	var stderr bytes.Buffer
	apply.Stderr = &stderr
	if err := apply.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrConflict, strings.TrimSpace(stderr.String()))
	}
	return paths, nil
}

// HasBranch reports whether the repository of dir has a branch of that name.
func HasBranch(ctx context.Context, dir, branch string) bool {
	_, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}
