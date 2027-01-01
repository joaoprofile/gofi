package loop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/verdict"
)

// readOnly reports whether a role changes no file: what may run beside
// another on the same tree.
func readOnly(rl role.Role) bool {
	return len(rl.Contract.Tools) > 0 && !slices.Contains(rl.Contract.Tools, "edit") &&
		!slices.Contains(rl.Contract.Tools, "write") && !slices.Contains(rl.Contract.Tools, "shell")
}

// lensable reports whether a node's roles run as lenses of one audit: the
// node runs in parallel, more than one role answers, and none writes.
func lensable(n Node, roles []role.Role) bool {
	if !n.Parallel || len(roles) < 2 {
		return false
	}
	for _, rl := range roles {
		if !readOnly(rl) {
			return false
		}
	}
	return true
}

// runLenses runs the roles of an audit at once, as lenses of one iteration
// (0002, D17): each in a session of its own, writing its own verdict, at
// most loop.audit_parallel at a time. Then, in order, their verdicts merge
// into the context's — by fingerprint, without a model.
func (r *Runner) runLenses(ctx context.Context, name string, roles []role.Role, s *State) error {
	roles, kept := r.affected(name, roles, s)
	if why, short := r.shortOfLenses(s, len(roles)); short {
		return errors.New(why)
	}
	s.Iter++
	s.Agent = name
	s.Lenses = nil
	for _, rl := range roles {
		s.Lenses = append(s.Lenses, rl.Name)
	}
	type job struct {
		a    *AgentState
		turn Turn
		res  TurnResult
		err  error
	}
	jobs := make([]*job, len(roles))
	for i, rl := range roles {
		tier := r.tierOf(rl.Name, s)
		s.Worked = append(s.Worked, Ran{Node: name, Role: rl.Name})
		id := fmt.Sprintf("%s-%s", AgentID(name, s.Iter), rl.Name)
		elicit := filepath.ToSlash(filepath.Join(RunsDir, s.Run, "elicit-"+id+".json"))
		a := &AgentState{ID: id, Node: name, Role: rl.Name, Tier: tier, Iter: s.Iter, Status: AgentWorking, Started: r.now()}
		_ = saveAgent(r.Root, s.Run, a)
		jobs[i] = &job{a: a, turn: Turn{Node: name, Role: rl.Name, Agent: id, Iter: s.Iter, Prompt: withChange(r.Brief(rl, s, elicit), r.work(), s, rl, nil), Shared: sharedText(r.work(), s, rl), ElicitFile: elicit, Tier: tier, Raised: s.Raised[rl.Name] > 0, Tools: lensTools(rl), BudgetUSD: r.Policy.turnBudget(s.CostUSD, len(roles))}}
	}
	limit := r.Policy.AuditParallel
	if limit <= 0 || limit > len(jobs) {
		limit = len(jobs)
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	// The lenses open on the same words, and started at once each would write
	// them to the cache. One goes first — of the tools most of them have, what
	// a cache is keyed by — and the rest once it is answered.
	warm := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(warm) }) }
	lead := -1
	if r.LensWarm > 0 && len(jobs) > 1 {
		lead = leadLens(roles)
		jobs[lead].turn.Warmed = release
	} else {
		release()
	}
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i == lead {
				defer release()
			} else {
				select {
				case <-warm:
				case <-time.After(r.LensWarm):
				case <-ctx.Done():
				}
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			tctx, why, cancel := r.Policy.turnContext(ctx, j.turn.Role)
			j.res, j.err = r.Agent.Run(tctx, j.turn)
			cancel()
			j.err = why(j.err)
		}()
	}
	wg.Wait()
	var failed []error
	for _, j := range jobs {
		s.CostUSD += j.res.CostUSD
		j.a.Ended, j.a.CostUSD, j.a.Seconds, j.a.Status, j.a.Usage, j.a.Model = r.now(), j.res.CostUSD, j.res.Seconds, AgentDone, j.res.Usage, j.res.Model
		if j.err != nil {
			j.a.Status, j.a.Error = AgentFailed, j.err.Error()
			failed = append(failed, fmt.Errorf("%s: %w", j.turn.Role, j.err))
		}
		_ = saveAgent(r.Root, s.Run, j.a)
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}
	return r.mergeLenses(s, name, kept)
}

// lensTools are the tools a role has as one lens of several: its contract's
// without the memory, which is gofi's to write from the merged verdict. A
// lens with a tool the others lack opens on a prefix of its own, and writes
// to the cache what they read from it (0004, O3).
func lensTools(rl role.Role) []string {
	return slices.DeleteFunc(slices.Clone(rl.Contract.Tools), func(t string) bool { return t == "memory" })
}

// leadLens is the lens whose tools the most lenses have, the first of them.
func leadLens(roles []role.Role) int {
	key := func(rl role.Role) string {
		t := lensTools(rl)
		sort.Strings(t)
		return strings.Join(t, ",")
	}
	count := map[string]int{}
	for _, rl := range roles {
		count[key(rl)]++
	}
	lead := 0
	for i, rl := range roles {
		if count[key(rl)] > count[key(roles[lead])] {
			lead = i
		}
	}
	return lead
}

// mergeLenses reads the verdict each lens of this iteration wrote and writes
// the context's, merged. A lens that wrote none stops the run, as an audit
// that wrote none does.
func (r *Runner) mergeLenses(s *State, name string, kept []string) error {
	lenses := append([]string{}, s.Lenses...)
	sort.Strings(lenses)
	var vs []*verdict.Verdict
	var missing []string
	for _, l := range lenses {
		v, err := r.Verdicts.ReadLens(s.Context, l)
		if err != nil {
			return err
		}
		if v == nil || v.Run != s.Run || v.Iter != s.Iter {
			missing = append(missing, l)
			continue
		}
		vs = append(vs, v)
	}
	if len(missing) > 0 {
		return fmt.Errorf("a lente %s não gravou o veredicto desta execução (verdict_write com lens, run %s, iter %d)", strings.Join(missing, ", "), s.Run, s.Iter)
	}
	merged, conflicts := verdict.Merge(s.Context, s.Run, s.Iter, vs)
	merged.Lenses = append(merged.Lenses, kept...)
	s.Audited = r.markAudit(vs, kept, s)
	if err := r.Verdicts.Write(merged); err != nil {
		return err
	}
	s.Ambiguous = conflicts
	why := fmt.Sprintf("%d lentes, %d achados", len(vs), len(merged.Findings))
	if len(conflicts) > 0 {
		why += fmt.Sprintf(", %d com dono divergente (vale o do contrato)", len(conflicts))
	}
	r.emit(s, Event{Ev: "merge", Node: name, Why: why})
	return nil
}
