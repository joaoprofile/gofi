package delivery

import (
	"fmt"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// one is one run of a change, from the tree it works on to how it ended.
type one struct {
	*Delivery
	o                    Options
	wait                 time.Duration
	report               func(loop.Event)
	run, change, context string
	// prior is the run as it was, when this resumes one.
	prior *loop.State
	// work is the tree the run works on: the project's own, checkpointed in
	// git by cp when it is a repository, or the worktree tree.
	work string
	cp   *worktree.Checkpoint
	tree *worktree.Tree
	// taken is the run whose kept work this one takes up, from the node
	// takenAt on.
	taken   *loop.State
	takenAt string
}

// say tells the person at the terminal; a run that writes events tells
// nobody but them.
func (r *one) say(text string) {
	if !r.o.Events {
		fmt.Fprintln(r.Out, "  "+text)
	}
}

// record writes an event of the run past its terminal node, and reports it.
func (r *one) record(ev, to, why string) {
	r.report(loop.AppendEvent(r.Root, r.run, loop.Event{Ev: ev, Node: r.run, To: to, Why: why}))
}

// name says which run this is, of which change and context: a new one, or
// the one it resumes.
func (r *one) name() error {
	var err error
	if r.o.Resume == "" {
		r.change = r.o.Change
		if r.context, err = sealedChange(r.Root, r.change); err != nil {
			return err
		}
		if r.run = r.o.RunID; r.run == "" {
			r.run = newRunID(r.Root)
		}
		return nil
	}
	if r.prior, err = loop.LoadState(r.Root, r.o.Resume); err != nil {
		return err
	}
	r.run, r.change, r.context = r.o.Resume, r.prior.Change, r.prior.Context
	return nil
}

// wip is the commit that keeps the work of a run not accepted.
func wip(s *loop.State) string {
	return fmt.Sprintf("wip(%s): %s — %s (%s)", s.Context, s.Change, s.Outcome, s.Run)
}
