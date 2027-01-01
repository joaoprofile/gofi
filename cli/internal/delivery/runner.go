package delivery

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/graph/workspace"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/pack"
	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/sensor"
	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/surface"
)

// runner is the loop over the change, set up in the run's tree: who works on
// it, what senses it, and what the run started from.
func (r *one) runner(ctx context.Context, f *loop.Flow, policy loop.Policy) (*loop.Runner, error) {
	open, err := r.Sessions(r.work, r.o.Mode)
	if err != nil {
		return nil, err
	}
	roles, problems := role.Load(layout.RoleDirs(r.work)...)
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	if r.o.Audit == AuditSingle {
		roles = slices.DeleteFunc(roles, func(rl role.Role) bool { return rl.Contract.Stage == "audit" && rl.Name != generalLens })
	}
	facts, err := changeFacts(r.Config, r.work, r.change)
	if err != nil {
		return nil, err
	}
	sensors, err := r.sensors()
	if err != nil {
		return nil, err
	}
	// The language's pack also says which files are tests: what the loop
	// sends to the test role, not to the code's.
	langPack, err := surface.BackendPack(r.Config)
	if err != nil {
		return nil, err
	}
	parts, err := surface.TreeOf(r.Config)
	if err != nil {
		return nil, err
	}
	if err := stage.CaptureGraph(r.work, r.run); err != nil {
		return nil, fmt.Errorf("baseline do grafo: %w", err)
	}
	if err := stage.CaptureIntegrity(ctx, r.work, r.run); err != nil {
		return nil, fmt.Errorf("baseline da integridade: %w", err)
	}
	// A change run again takes up the work its last run kept when that run
	// spent its limits on this same contract: after the baselines, so the
	// graph's diff and the integrity are still read against where the change
	// started (0004, §2.5).
	if r.prior == nil && !r.o.Fresh && (r.tree != nil || r.cp != nil) {
		r.taken, r.takenAt = r.takeUp(ctx, f)
	}
	// Only a worktree's node_modules are links gofi made; one the person
	// linked in the project's tree is theirs.
	deps := nodeDependencies{work: r.work, manifests: surface.Manifests(r.Config)}
	if r.tree != nil {
		deps.links = surface.DependencyDirs(r.Config, r.Root)
	}
	lr := &loop.Runner{
		Root: r.Root, Work: r.work, Flow: f, LensWarm: lensWarm, Brief: loop.DefaultBrief, Roles: roles, Facts: facts,
		Agent:    &engineAgent{root: r.Root, work: r.work, run: r.run, open: open, out: r.Out, quiet: r.o.Events},
		Sensors:  sensor.Runner{Root: r.work, Commands: sensors, Cache: true, LeavesOut: surface.LeavesOut(r.Config)},
		Verdicts: r.Verdicts(r.work),
		Gate:     r.gate(),
		// A package an agent chose is installed only when the person says so.
		Dependencies: deps,
		Policy:       policy,
		// The tests the test role writes are the backend's; a screen's are
		// still its own role's (0004, O6). Source is every surface's: no
		// role changes, unseen, the code of a surface that is not its own.
		IsTest:   parts.IsTestOf(surface.Backend),
		IsSource: parts.IsSource,
		Surface:  parts.KindOf,
		Serial:   r.Config.Loop != nil && r.Config.Loop.Implement == config.LoopImplementSerial,
		Guides:   layerGuides(r.work, langPack, surface.BackendLanguage(r.Config)),
		Reach:    stage.Reach(r.work, r.run, langPack),
		OnEvent:  r.report,
	}
	if parts.Forkable() {
		lr.Forks = runForks{root: r.Root, work: r.work, cfg: r.Config, parts: parts}
	}
	return lr, nil
}

// start runs the loop to its end: a new run, which says where it works
// before its first node, or the one this resumes.
func (r *one) start(ctx context.Context, lr *loop.Runner) (*loop.State, error) {
	if r.prior != nil {
		return lr.Resume(ctx, r.run)
	}
	return lr.StartIn(ctx, r.run, r.change, r.context, func(s *loop.State) {
		switch {
		case r.tree != nil:
			s.Worktree, s.Branch, s.Base = r.tree.Dir, r.tree.Branch, r.tree.Base
		case r.cp != nil:
			s.Base = r.cp.Branch
		}
		if r.taken != nil {
			s.TakeUp(r.taken, r.takenAt)
		}
	})
}

// sensors are the commands of the run's stages: those of the surfaces the
// change touches, and gofi's own.
func (r *one) sensors() (map[string]pack.Command, error) {
	surfaces, err := surface.Touched(r.Config, r.work, r.change)
	if err != nil {
		return nil, err
	}
	cmds, err := surface.Commands(r.Config, r.work, surfaces)
	if err != nil {
		return nil, err
	}
	own := func(name string, instead *pack.Command, command pack.Command) {
		if _, set := cmds[name]; set {
			return // the project's word for the stage
		}
		if instead != nil {
			command = *instead
		}
		cmds[name] = command
	}
	// The graph stage needs an extractor of the backend's language: without
	// one it is not checked, never failed — a repair cannot install it.
	if surface.HasGraph(r.Config) && workspace.CanExtract(r.work, surface.BackendLanguage(r.Config)) {
		own("graph", r.Graph, stage.GraphCommand(r.change, r.run))
	}
	own("trace", r.Trace, stage.TraceCommand(r.change, r.run))
	own("integrity", r.Integrity, stage.IntegrityCommand(r.run))
	return cmds, nil
}

// gate is where the run asks the person: on disk, for any terminal to
// answer, and at this one when somebody is at it.
func (r *one) gate() loop.Gate {
	if r.Gate != nil {
		return r.Gate
	}
	g := &loop.FileGate{Root: r.Root, Run: r.run, Timeout: r.wait}
	if !r.o.Events && r.Ask != nil {
		g.Local = r.Ask(r.run)
	}
	return g
}
