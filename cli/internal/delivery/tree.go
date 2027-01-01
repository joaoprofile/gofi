package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// enter is the tree the run works on. In a worktree the agents, the sensors,
// the verdict and the archive work on the run's own tree and branch; the
// state stays at the root, where gofi ps and gofi watch read every run.
func (r *one) enter(ctx context.Context) error {
	switch {
	case r.prior != nil && r.prior.Worktree != "":
		r.tree = &worktree.Tree{Root: r.Root, Dir: r.prior.Worktree, Branch: r.prior.Branch, Base: r.prior.Base}
	case r.prior == nil && r.o.Worktree:
		committed, err := commitApproved(ctx, r.Root, r.change)
		if err != nil {
			return err
		}
		if committed {
			r.say(i18n.T("run.contract.committed", r.change))
		}
		if r.tree, err = worktree.Prepare(ctx, r.Root, r.run, r.change, surface.DependencyDirs(r.Config, r.Root)...); err != nil {
			return err
		}
	}
	if r.tree != nil {
		r.work = r.tree.Dir
		r.tree.Derived, r.tree.Regenerate = stage.Derived, r.regenerate()
	}
	// What the run starts — the agents, the gofi MCP server, the git hooks
	// of its commit — works on the tree the run works on: its worktree, or
	// the project it found. Always said, never left to the .gofi.yaml, whose
	// project.root names the project it was written in — the original, in a
	// copy of it.
	return os.Setenv(config.EnvRoot, r.work)
}

// regenerate writes the derived files of a tree again.
func (d *Delivery) regenerate() func(context.Context, string) error {
	if d.Regenerate != nil {
		return d.Regenerate
	}
	return stage.Regenerate
}

// checkpoint is the git checkpoint of a run in the project's own tree (0002,
// D14): it starts from a clean tree, and its end is one commit, or its work
// kept on a branch of its own. There is none when the project is not in a
// repository with a commit. A new run starts only from a clean tree — the
// open changes, approved and maybe not yet committed, and the derived files
// aside —, a resumed one only on the branch it started on.
func (r *one) checkpoint(ctx context.Context) error {
	if r.prior != nil && r.prior.Base == "" {
		return nil // started with no checkpoint: it ends with none
	}
	cp, ok := worktree.OpenCheckpoint(ctx, r.Root)
	if !ok {
		return nil
	}
	// The change's own folder may be edited while the run is not started:
	// it is the contract the person is writing.
	cp.Keep = contract.ChangeHomes(r.Root)
	if dir, ok := contract.FindChange(r.Root, r.change); ok {
		cp.Keep = append(cp.Keep, dir)
	}
	cp.Derived, cp.Regenerate = stage.Derived, r.regenerate()
	if r.prior != nil {
		if r.prior.Base != cp.Branch {
			return errors.New(i18n.T("run.checkpoint.moved", r.run, r.prior.Base, cp.Branch, r.prior.Base))
		}
		r.cp = cp
		return nil
	}
	dirty, err := cp.Dirty(ctx)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		if len(dirty) > 5 {
			dirty = append(dirty[:5], "…")
		}
		return errors.New(i18n.T("run.dirty", r.change, strings.Join(dirty, ", ")))
	}
	r.cp = cp
	return nil
}

// shelve leaves no commit of a run not accepted: its work goes to a branch
// of its own, gofi/<change>, and the tree back to where the run started
// (0002, D14).
func (r *one) shelve(ctx context.Context, s *loop.State) error {
	branch, err := r.cp.Shelve(ctx, "gofi/"+s.Change, wip(s))
	if err != nil {
		return fmt.Errorf("keep the work of %s: %w", s.Run, err)
	}
	if branch == "" {
		return nil
	}
	s.Kept = branch
	_ = loop.SaveState(r.Root, s)
	r.record("work.kept", branch, "")
	r.say(i18n.T("run.checkpoint.kept", branch))
	return nil
}

// retire gives back the worktree of a run that ended without being accepted:
// its work is committed on its branch, which is kept when it holds
// something, and the checkout is removed — an ended run is never resumed.
func (r *one) retire(ctx context.Context, s *loop.State) error {
	kept, err := r.tree.Retire(ctx, wip(s))
	if err != nil {
		return fmt.Errorf("give back the worktree of %s: %w", s.Run, err)
	}
	said := i18n.T("run.retired.empty", r.tree.Branch)
	if kept {
		s.Kept = r.tree.Branch
		said = i18n.T("run.checkpoint.kept", r.tree.Branch)
	}
	s.Worktree = ""
	_ = loop.SaveState(r.Root, s)
	r.record("worktree.retired", s.Kept, "")
	r.say(said)
	return nil
}
