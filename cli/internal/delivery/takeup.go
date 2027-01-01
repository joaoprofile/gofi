package delivery

import (
	"context"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// keptWork is the run whose work a new run of a change takes up: the last
// run of the change, when it ended exhausted — its limits or its budget
// spent, not a contract to amend —, kept its work on a branch that is still
// there and ran the contract as it is now. An ended run is never resumed;
// what it paid for is not paid again (0004, §2.5).
func keptWork(ctx context.Context, root, work, change string) *loop.State {
	runs, err := loop.List(root)
	if err != nil {
		return nil
	}
	for _, r := range runs {
		s := r.State
		if s.Change != change {
			continue
		}
		// The newest run of the change is the one that says.
		if s.Node != "" || s.Outcome != "exhausted" || s.Kept == "" || s.Digest == "" {
			return nil
		}
		dir, ok := contract.FindChange(work, change)
		if !ok || loop.ChangeDigest(work, dir) != s.Digest || !worktree.HasBranch(ctx, root, s.Kept) {
			return nil
		}
		return s
	}
	return nil
}

// takeUp brings the work the change's last run kept to the tree this run
// works on, and says where the run then starts: the flow's first sensors,
// which say what is left of the work to do. Nothing is taken up — and the
// run starts from nothing, as before — when there is no such work, the flow
// has no sensor, or the work no longer applies to the tree.
func (r *one) takeUp(ctx context.Context, f *loop.Flow) (*loop.State, string) {
	node := f.FirstSensor()
	if node == "" {
		return nil, ""
	}
	prior := keptWork(ctx, r.Root, r.work, r.change)
	if prior == nil {
		return nil, ""
	}
	// The derived files are written again by the run; gofi's own folder is
	// never the work.
	wrote, err := worktree.Carry(ctx, r.work, prior.Kept, func(p string) bool {
		return stage.Derived(p) || strings.HasPrefix(p, ".gofi/")
	})
	if err != nil {
		r.say(i18n.T("run.takeup.refused", prior.Run, prior.Kept))
		return nil, ""
	}
	if len(wrote) == 0 {
		return nil, ""
	}
	r.say(i18n.T("run.takeup", len(wrote), prior.Run, prior.Kept))
	return prior, node
}
