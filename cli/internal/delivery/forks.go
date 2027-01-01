package delivery

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// runForks makes the second tree of a run that implements its backend and
// its screens at once (0004, O8).
type runForks struct {
	root, work string
	cfg        *config.GofiConfig
	parts      surface.Tree
}

func (f runForks) Fork(ctx context.Context, run string) (loop.Fork, error) {
	dir := worktree.Location(f.root, run+worktree.ForkSuffix)
	// A turn with no skills, laws nor SDK is not worth running: a project
	// that keeps .claude out of git has one writer after another.
	t, err := worktree.NewFork(ctx, f.work, dir, []string{config.FileName, layout.Home()}, surface.DependencyDirs(f.cfg, f.work)...)
	if err != nil {
		return nil, err
	}
	// The baselines verify reads graph, trace and integrity against.
	base := filepath.FromSlash(loop.BaselineDir(run))
	if err := os.CopyFS(filepath.Join(dir, base), os.DirFS(filepath.Join(f.work, base))); err != nil && !os.IsNotExist(err) {
		t.Discard(context.WithoutCancel(ctx))
		return nil, err
	}
	return runFork{t, f.parts}, nil
}

type runFork struct {
	*worktree.Fork
	parts surface.Tree
}

func (f runFork) Dir() string { return f.Fork.Dir }

func (f runFork) Discard() { f.Fork.Discard(context.Background()) }

// Join brings the screens' files as they are, and merges what is no
// surface's: the context's memory, which both sides close with, keeps the
// lines of both.
func (f runFork) Join(ctx context.Context, foreign func(string) bool) (brought, clashed []string, err error) {
	memory := layout.Home() + "/memory/"
	return f.Fork.Join(ctx, func(p string) worktree.Take {
		if strings.HasPrefix(p, ".gofi/") || stage.Derived(p) || foreign(p) {
			return worktree.TakeNone // gofi's own, or the backend's
		}
		if part, _ := f.parts.Of(p); part != nil && part.Kind != surface.Backend {
			return worktree.TakeOwn
		}
		return worktree.TakeMerge
	}, func(p string) bool { return strings.HasPrefix(p, memory) })
}
