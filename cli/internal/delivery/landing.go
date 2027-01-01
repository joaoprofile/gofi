package delivery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/sensor"
	"github.com/joaoprofile/gofi/cli/internal/stage"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/trace"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// traced is the trace matrix of an accepted change; nil for one that was
// not.
func (r *one) traced(s *loop.State) []trace.Row {
	if s.Outcome != "accepted" {
		return nil
	}
	rows, _ := stage.Trace(r.work, r.Config, r.change)
	if rows == nil {
		rows = []trace.Row{}
	}
	return rows
}

// archive moves an accepted change to its archive and, in the project's own
// tree, makes the run the one commit it is.
func (r *one) archive(ctx context.Context, s *loop.State) (string, error) {
	all, err := contract.Docs(r.work)
	if err != nil {
		return "", err
	}
	// Where the change was, for the commit that moves it to its archive.
	from, _ := contract.FindChange(r.work, r.change)
	res, err := contract.Archive(r.work, all, r.change, time.Now().Format("2006-01-02"))
	if err != nil {
		return "", fmt.Errorf("%s — gofi change archive %s: %w", i18n.T("run.archive_failed"), r.change, err)
	}
	r.say(i18n.T("change.archive.moved", res.Dir))
	if r.cp == nil {
		return res.Dir, nil
	}
	message := commitMessage(r.work, s)
	if err := r.cp.Commit(ctx, message, from, filepath.ToSlash(res.Dir)); err != nil {
		return res.Dir, fmt.Errorf("commit %s: %w", r.cp.Branch, err)
	}
	s.Landing = loop.LandingDone
	_ = loop.SaveState(r.Root, s)
	r.record("land.done", "", r.cp.Branch)
	subject, _, _ := strings.Cut(message, "\n")
	r.say(i18n.T("run.checkpoint.done", subject, r.cp.Branch))
	return res.Dir, nil
}

// land lands an accepted run's branch on the base: once every change it
// depends on has landed, and while the project's tree is clean — waiting up
// to wait otherwise, the person's work never touched. Landed, the worktree
// goes; a conflict, or a branch that no longer passes on a base that moved,
// keeps the branch for the person. The outcome is accepted only when it
// landed.
func (r *one) land(ctx context.Context, s *loop.State) (string, error) {
	tree := r.tree
	// Committed here, not where the run was accepted: a resume that lands a
	// run whose commit failed commits it first. Nothing left to commit is
	// not an error.
	message := commitMessage(tree.Dir, s)
	if tree.Ahead(ctx) {
		message = "chore: regenerate the indexes of " + s.Change
	}
	if err := tree.Commit(ctx, message); err != nil {
		return loop.LandingWaiting, fmt.Errorf("commit %s: %w", tree.Branch, err)
	}
	var deps []string
	if all, err := contract.Docs(tree.Dir); err == nil {
		for _, c := range contract.Changes(all) {
			if c.ID == s.Change {
				deps = c.DependsOn
			}
		}
	}
	if n, overlap := tree.BaseMoved(ctx); n > 0 {
		both := i18n.T("run.land.no_overlap")
		if len(overlap) > 0 {
			both = strings.Join(overlap, ", ")
		}
		why := i18n.T("run.land.base_moved", n, tree.Base, both)
		r.record("land.base_moved", "", why)
		r.say(why)
	}
	recheckOnMove(r.Root, r.Config, s, tree)
	// The landing so far, on record for gofi ps, gofi watch and a resume.
	at := func(landing, ev, why string) {
		s.Landing = landing
		_ = loop.SaveState(r.Root, s)
		r.record(ev, "", why)
	}
	deadline := time.Now().Add(r.wait)
	for {
		var why string
		if i := slices.IndexFunc(deps, func(d string) bool { return !worktree.Landed(ctx, r.Root, tree.Base, d) }); i >= 0 {
			why = i18n.T("run.land.depends", deps[i])
		} else {
			err := tree.Land(ctx)
			switch {
			case err == nil:
				s.Recheck = nil
				at(loop.LandingDone, "land.done", tree.Base)
				r.say(i18n.T("run.land.done", tree.Branch, tree.Base))
				// Approved, they were installed in the worktree that goes now:
				// the next run reads the project's node_modules.
				if left := notInstalled(r.Root, s.Dependencies); len(left) > 0 {
					why := i18n.T("run.land.dependencies", strings.Join(left, ", "))
					r.record("land.dependencies", "", why)
					r.say(why)
				}
				_ = tree.Remove(ctx)
				return "accepted", nil
			case errors.Is(err, worktree.ErrConflict):
				at(loop.LandingConflict, "land.conflict", err.Error())
				return loop.LandingConflict, fmt.Errorf("%s: %w", i18n.T("run.land.conflict", tree.Branch, tree.Base, tree.Dir), err)
			case errors.Is(err, worktree.ErrBroken):
				at(loop.LandingConflict, "land.conflict", err.Error())
				return loop.LandingConflict, fmt.Errorf("%s: %w", i18n.T("run.land.broken", tree.Branch, tree.Base, tree.Dir, s.Run), err)
			case errors.Is(err, worktree.ErrDirty), errors.Is(err, worktree.ErrMoved), errors.Is(err, worktree.ErrRaced):
				why = err.Error()
			default:
				return loop.LandingWaiting, err
			}
		}
		if s.Landing != loop.LandingWaiting {
			at(loop.LandingWaiting, "land.waiting", why)
			r.say(i18n.T("run.land.waiting", tree.Branch, why))
		}
		if time.Now().After(deadline) {
			return loop.LandingWaiting, errors.New(i18n.T("run.land.gave_up", tree.Branch, s.Run))
		}
		select {
		case <-ctx.Done():
			return loop.LandingWaiting, ctx.Err()
		case <-time.After(landPoll):
		}
	}
}

// recheckStages are what a branch rebased on a base that moved has to pass
// before it lands: that it compiles and its tests pass. The rest was said of
// the change, and the base does not change it.
var recheckStages = []string{"build", "test"}

// recheckOnMove has the landing of a run build and test the surfaces either
// side touched, once its base moved (0004, O10). What is due is kept in the
// run's state before the rebase, so a landing taken up again still owes it;
// a base that did not move owes nothing, and lands at once.
func recheckOnMove(root string, cfg *config.GofiConfig, s *loop.State, tree *worktree.Tree) {
	parts, err := surface.TreeOf(cfg)
	if err != nil {
		return // the run itself would not have started
	}
	tree.OnMoved = func(files []string) {
		for _, f := range files {
			if stage.Derived(f) || strings.HasPrefix(f, ".gofi/") || strings.HasPrefix(f, "specs/") || strings.HasPrefix(f, layout.Home()+"/") {
				continue
			}
			if p, _ := parts.Of(f); p != nil && !slices.Contains(s.Recheck, p.Kind) {
				s.Recheck = append(s.Recheck, p.Kind)
			}
		}
		_ = loop.SaveState(root, s)
	}
	tree.Recheck = func(ctx context.Context) error {
		if len(s.Recheck) == 0 {
			return nil
		}
		cmds, err := surface.Commands(cfg, tree.Dir, s.Recheck)
		if err != nil {
			return err
		}
		res := sensor.Runner{Root: tree.Dir, Commands: cmds, Cache: true, LeavesOut: surface.LeavesOut(cfg)}.Run(ctx, recheckStages)
		if len(res.Failed) == 0 {
			return nil
		}
		return errors.New(strings.Join(res.Failed, ", ") + "\n" + strings.TrimSpace(loop.FormatFindings(res.Findings)))
	}
}

// notInstalled are the dependencies the person approved in a run that the
// project's own node_modules does not have.
func notInstalled(root string, deps []loop.Dependency) []string {
	var out []string
	for _, d := range deps {
		if d.State != loop.DepRefused && !hasPackage(root, d) {
			out = append(out, d.String()+" ("+d.Manifest+")")
		}
	}
	return out
}

// hasPackage reports whether a dependency has its folder in the node_modules
// beside its manifest, or above it.
func hasPackage(root string, d loop.Dependency) bool {
	for dir := path.Dir(d.Manifest); ; dir = path.Dir(dir) {
		if fileExists(filepath.Join(root, filepath.FromSlash(dir), "node_modules", filepath.FromSlash(d.Name))) {
			return true
		}
		if dir == "." || dir == "/" {
			return false
		}
	}
}

// landable is a run accepted in a worktree that has not landed: resumed, it
// only lands.
func landable(s *loop.State) bool {
	return s.Node == "" && s.Outcome == "accepted" && s.Worktree != "" && s.Landing != loop.LandingDone
}

// commitMessage is the commit an accepted change becomes.
func commitMessage(work string, s *loop.State) string {
	fallback := fmt.Sprintf("feat(%s): %s", s.Context, s.Change)
	data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(loop.CommitFile(s.Run))))
	if err != nil {
		return fallback
	}
	// The delivery's message, when it reads as one: a subject line of a
	// commit, then the body.
	msg := strings.TrimSpace(string(data))
	msg = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(msg, "```"), "```"))
	subject, _, _ := strings.Cut(msg, "\n")
	if subject == "" || len(subject) > 100 || strings.HasPrefix(subject, "#") {
		return fallback
	}
	return msg
}

// Collect gives back every worktree gofi made for a run that no
// longer needs one: ended without landing, or that never got a state. A run
// in progress, paused, interrupted or with a landing still to do keeps its
// tree.
func Collect(ctx context.Context, out io.Writer, root string) error {
	trees, err := worktree.Trees(ctx, root)
	if err != nil {
		return err
	}
	freed := 0
	for _, t := range trees {
		// A fork of a live run is that run's; of a dead one, nobody's.
		run := strings.TrimSuffix(filepath.Base(t.Dir), worktree.ForkSuffix)
		if l, ok := loop.ReadLock(root, run); ok && loop.Alive(l.PID) {
			fmt.Fprintln(out, "  "+i18n.T("run.gc.busy", run))
			continue
		}
		s, serr := loop.LoadState(root, run)
		if serr != nil || run != filepath.Base(t.Dir) {
			s = nil
		}
		if s != nil && (s.Node != "" || landable(s)) {
			fmt.Fprintln(out, "  "+i18n.T("run.gc.open", run))
			continue
		}
		if s != nil && s.Base != "" {
			t.Base = s.Base
		}
		kept, err := t.Retire(ctx, fmt.Sprintf("wip: %s — given back by gofi run --gc", run))
		if err != nil {
			fmt.Fprintln(out, "  "+i18n.T("run.gc.failed", run, err))
			continue
		}
		freed++
		if kept {
			fmt.Fprintln(out, "  "+i18n.T("run.gc.kept", run, t.Branch))
		} else {
			fmt.Fprintln(out, "  "+i18n.T("run.gc.removed", run))
		}
		if s != nil {
			s.Worktree = ""
			if kept {
				s.Kept = t.Branch
			}
			_ = loop.SaveState(root, s)
		}
	}
	fmt.Fprintln(out, "  "+i18n.T("run.gc.done", freed, len(trees)))
	return nil
}

// SettleLandings records the landings a person finished by hand: a run left
// in conflict whose branch, or whose archived change, the base now holds.
func SettleLandings(ctx context.Context, root string) {
	infos, _ := loop.List(root)
	for _, i := range infos {
		s := i.State
		if i.Liveness != loop.Ended || s.Landing != loop.LandingConflict || s.Base == "" || s.Branch == "" {
			continue
		}
		if !worktree.Integrated(ctx, root, s.Base, s.Branch) && !worktree.Landed(ctx, root, s.Base, s.Change) {
			continue
		}
		s.Landing = loop.LandingDone
		if loop.SaveState(root, s) == nil {
			loop.AppendEvent(root, s.Run, loop.Event{Ev: "land.done", Node: s.Run, Why: s.Base + " (integrada à mão)"})
		}
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
