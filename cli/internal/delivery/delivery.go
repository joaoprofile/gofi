package delivery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// Delivery carries the approved changes of a project out: one of them (Run),
// those of a context (Context) or every open one, side by side (All). It is
// the one executor behind gofi run, gofi ask and the chat.
type Delivery struct {
	Root   string
	Config *config.GofiConfig
	Out    io.Writer
	Ports
}

// Opener opens the session of one turn: in a tree, for the side of the
// change it writes — empty, the whole —, of a role, at a tier, with the
// tools its contract grants and what it may spend.
type Opener func(dir, side, role string, tier host.Tier, grant []string, budget float64) engine.Session

// Starter carries one change of a batch out and returns how its run ended.
type Starter func(ctx context.Context, root string, j Job, o BatchOptions, progress io.Writer) (*loop.State, error)

// Ports are what a delivery reaches outside the project's tree: the engine,
// the person, and the running gofi as a process. The first four are the
// caller's to give; each of the others, when set, takes the place of what
// gofi does itself.
type Ports struct {
	// Ready refuses a project this gofi cannot work on; nil refuses none.
	Ready func() error
	// Sessions opens the sessions of the turns that work on a tree.
	Sessions func(work, mode string) (Opener, error)
	// Verdicts are the verdicts the audit of a tree writes.
	Verdicts func(work string) loop.Verdicts
	// Ask asks a run's question where the person is; nil, there is nobody
	// here, and the answer comes from another terminal (gofi answer).
	Ask func(run string) func(context.Context, *intake.Elicitation) (map[string]string, bool)

	// Gate asks the person; nil, the run's own gate, on disk.
	Gate loop.Gate
	// Start carries out a change of a batch; nil, a gofi run of its own.
	Start Starter
	// Regenerate writes a tree's derived files; nil, gofi index.
	Regenerate func(ctx context.Context, dir string) error
	// Graph, Trace and Integrity are the commands of gofi's own stages.
	Graph, Trace, Integrity *pack.Command
}

// Run carries one approved change out through a flow and, accepted, archives
// it. The outcome is accepted only when, in a worktree, it landed too.
func (d *Delivery) Run(ctx context.Context, o Options) (string, error) {
	if o.Flow == "" {
		o.Flow = "delivery"
	}
	f, err := loop.Load(d.Root, o.Flow)
	if err != nil {
		return "", err
	}
	for _, p := range loop.Check(f, nil) {
		if p.Error {
			return "", fmt.Errorf("%s: %s — gofi flow check %s", f.Source, p.Message, o.Flow)
		}
	}
	if d.Ready != nil {
		if err := d.Ready(); err != nil {
			return "", err
		}
	}
	AgentsCallThisGofi()
	r := &one{Delivery: d, o: o, work: d.Root, report: humanReport(d.Out)}
	if o.Events {
		r.report = eventReport(d.Out)
	}
	if r.wait, err = gateTimeout(d.Config, o.GateTimeout); err != nil {
		return "", err
	}
	policy, err := runPolicy(d.Config, o.Budget)
	if err != nil {
		return "", err
	}
	if r.o.Audit, err = auditOf(d.Config, o.Audit); err != nil {
		return "", err
	}
	if err := r.name(); err != nil {
		return "", err
	}
	// A tree the run cannot start on is said before anything of it is
	// written.
	if inPlace := r.prior != nil && r.prior.Worktree == "" || r.prior == nil && !o.Worktree; inPlace {
		if err := r.checkpoint(ctx); err != nil {
			return "", err
		}
	}
	release, err := loop.Acquire(d.Root, r.run)
	if err != nil {
		return "", err
	}
	defer release()
	if err := r.enter(ctx); err != nil {
		return "", err
	}
	// Accepted and archived, a run in a worktree that has not landed yet
	// only lands: resuming it runs no agent again.
	if r.prior != nil && r.tree != nil && landable(r.prior) {
		return r.land(ctx, r.prior)
	}

	lr, err := r.runner(ctx, f, policy)
	if err != nil {
		return "", err
	}
	if !o.Events {
		fmt.Fprintln(d.Out, i18n.T("run.started", r.run, r.change, f.Source))
	}
	s, err := r.start(ctx, lr)
	result := loop.Event{Ev: "run.result", Node: r.run}
	defer func() {
		if o.Events {
			r.report(result)
		}
	}()
	if err != nil {
		result.Why = "stopped: " + err.Error()
		if !o.Events {
			fmt.Fprintln(d.Out, "\n  "+i18n.T("run.stopped", r.run, r.run))
		}
		return "", err
	}
	result.Why = s.Outcome
	if !o.Events {
		fmt.Fprintf(d.Out, "\n  %s\n", i18n.T("run.ended", r.run, s.Outcome, s.CostUSD))
	}
	// The report is written last, with how the run ended — committed, kept,
	// landed —; an accepted change's trace is read before it is archived.
	rows := r.traced(s)
	defer func() {
		if p, err := writeReport(d.Root, s, rows); err == nil {
			rel, _ := filepath.Rel(d.Root, p)
			r.say(i18n.T("run.report", filepath.ToSlash(rel), s.Run))
		}
	}()
	switch {
	case s.Outcome != "accepted" && r.cp != nil:
		return s.Outcome, r.shelve(ctx, s)
	case s.Outcome != "accepted" && r.tree != nil:
		return s.Outcome, r.retire(ctx, s)
	case s.Outcome != "accepted" || o.NoArchive:
		return s.Outcome, nil
	}
	if result.To, err = r.archive(ctx, s); err != nil || r.tree == nil {
		return s.Outcome, err
	}
	result.Why, err = r.land(ctx, s)
	return result.Why, err
}

// Context delivers every sealed change of a context, in the order their
// dependencies allow, and stops at the first not accepted. It is what a
// conductor hands the delivery to: the changes and their order are decided
// here, once.
func (d *Delivery) Context(ctx context.Context, name string, o Options) (string, error) {
	all, err := contract.Docs(d.Root)
	if err != nil {
		return "", err
	}
	changes, err := contract.SealedFor(all, name)
	if err != nil {
		return "", err
	}
	if len(changes) == 0 {
		return "", errors.New(i18n.T("ask.no_sealed", name))
	}
	for _, c := range changes {
		o.Change, o.Resume = c, ""
		outcome, err := d.Run(ctx, o)
		if err != nil || outcome != "accepted" {
			return outcome, err
		}
	}
	return "accepted", nil
}

// Options is one delivery: a change to run, or a run to resume.
type Options struct {
	Change, Resume, Flow, Mode string
	NoArchive                  bool
	// Budget, when set, bounds the run below loop.budget_usd: the share of
	// gofi run --all's budget left to it.
	Budget float64
	// Audit single audits by the general lens alone: what the lenses are
	// measured against.
	Audit string
	// Events writes the run's events as NDJSON, one per line, ending with a
	// run.result line — what the panel and the chat read.
	Events bool
	// GateTimeout overrides loop.gate_timeout (a duration; 0 does not wait).
	GateTimeout string
	// Worktree carries the run out in a worktree of its own, on the branch
	// gofi/<change>, and lands it on the current branch once accepted.
	Worktree bool
	// RunID names a new run; empty, one is made. A detached run is named by
	// the process that started it, so it can say which run it started.
	RunID string
	// Fresh starts from nothing a change whose last run spent its limits and
	// kept its work: without it, the new run takes that work up.
	Fresh bool
}
