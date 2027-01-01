package worktree

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// lockName is the file, in the repository's common git folder, that a git
// command over the list of worktrees holds while it runs. It stays there: a
// lock that is deleted can be held twice.
const lockName = "gofi-worktrees.lock"

// lockPoll is how often a busy lock is tried again. What holds it is a single
// git command.
const lockPoll = 10 * time.Millisecond

// listsWorktrees reports whether a git command reads or writes the list of
// worktrees. Git does not guard that list: an add that runs beside another
// add, a remove, a prune or a branch -d finds an entry half written, or has
// its own taken away, and fails.
func listsWorktrees(args []string) bool {
	return len(args) > 0 && (args[0] == "worktree" || args[0] == "branch")
}

// lockWorktrees holds the list of worktrees of dir's repository, against the
// other runs of this process and of any other, until release is called. The
// system drops the lock of a process that dies. Where there is no lock to
// take — no repository, a file system without locks — the command goes on
// without one, and says itself what is wrong.
func lockWorktrees(ctx context.Context, dir string) (release func(), err error) {
	none := func() {}
	common, err := git(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return none, ctx.Err()
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	f, err := os.OpenFile(filepath.Join(common, lockName), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return none, nil
	}
	for {
		held, err := tryLock(f)
		if err != nil {
			f.Close()
			return none, nil
		}
		if held {
			return func() { f.Close() }, nil // closing drops the lock
		}
		select {
		case <-ctx.Done():
			f.Close()
			return none, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}
