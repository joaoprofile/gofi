// Package conduct carries a plan of the intake out, phase by phase, with no
// screen (decision 0004, O12): which phase is next and what its turn says,
// what an elicitation left for the person, where the plan stops for review,
// what is handed to the loop, and the record of all of it. gofi ask and the
// chat are two fronts of the same plan — one waits for each step, the other
// draws it as it goes —, and decide none of this on their own.
package conduct

import (
	"context"
	"errors"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/runs"
)

// Options is who conducts a plan, and where.
type Options struct {
	Root string
	// Front is who conducts it — ask, chat —, for the record; empty, none is
	// kept.
	Front string
	// TierModel is the model that serves a tier; nil on a host that does not
	// name one.
	TierModel func(host.Tier) string
}

// Plan is a plan under way.
type Plan struct {
	o    Options
	res  *intake.Result
	next int // the phase to run next

	// decisions are what each role's elicitation left and what the person
	// answered: they end the role's turn (intake.WithDecisions). open is the
	// one not answered yet, and asked the phase that left it, not recorded
	// until it is.
	decisions map[string]decided
	open      *intake.Elicitation
	asked     *runs.Phase

	rec     *runs.Run
	model   string       // the model the running phase was given
	built   intake.Phase // the build handed to the loop
	outcome string
	verdict string
}

// decided is an elicitation and its answers.
type decided struct {
	e       *intake.Elicitation
	answers map[string]string
}

// New is the plan of an intake's result, before its first phase.
func New(res *intake.Result, o Options) *Plan {
	return &Plan{o: o, res: res, decisions: map[string]decided{}, outcome: runs.OutcomeStopped}
}

// Build reports whether phase i of a plan is the loop's to deliver: the flow
// that builds it, and the last phase that flow holds — the build and its
// audit are one delivery.
func Build(plan []intake.Phase, i int) (flow string, last int, ok bool) {
	if i >= len(plan) || plan[i].Elicit {
		return "", i, false
	}
	if flow, ok = loop.FlowFor(plan[i].Produces); !ok {
		return "", i, false
	}
	for last = i; last+1 < len(plan) && loop.Delivers(plan[last+1].Produces) && !plan[last+1].Elicit; last++ {
	}
	return flow, last, true
}

// At is how many phases of the plan started, the running one included.
func (p *Plan) At() int { return p.next }

// More reports whether a phase is left to run.
func (p *Plan) More() bool { return p.next < len(p.res.Plan) }

// Last is the phase that runs, or the last that did.
func (p *Plan) Last() intake.Phase { return p.res.Plan[p.next-1] }

// Next is the phase to run next.
func (p *Plan) Next() intake.Phase { return p.res.Plan[p.next] }

// Flow is the flow that delivers what comes next, when that is the loop's.
func (p *Plan) Flow() (string, bool) {
	flow, _, ok := Build(p.res.Plan, p.next)
	return flow, ok
}

// Record is the file the plan is recorded in; empty, before its first step or
// with no record kept.
func (p *Plan) Record() string {
	if p.rec == nil {
		return ""
	}
	return p.rec.Path()
}

// begin opens the plan's record with its first step. The record is for
// calibration: the plan does not wait on it.
func (p *Plan) begin() {
	if p.next == 0 && p.rec == nil && p.o.Front != "" {
		p.rec, _ = runs.Start(p.o.Root, p.o.Front, p.res)
	}
}

// Turn is one phase as its session gets it.
type Turn struct {
	Phase intake.Phase
	// Text is the turn. Model is the one the session must run it on; empty,
	// the session's own: a phase at its role's contract tier invokes the
	// skill, which names that tier's model.
	Text, Model string
}

// Turn starts the next phase. Each runs in a session of its own: it reads
// what the phases before it left on disk, never their conversation. A phase
// the router raised above its role's contract runs on its tier's model, as
// the role — invoking the skill would run it on the contract's —, when the
// session can change its model (raise).
func (p *Plan) Turn(raise bool) Turn {
	p.begin()
	ph := p.Next()
	t := Turn{Phase: ph}
	if raise && ph.AsRole() && p.o.TierModel != nil {
		t.Model = p.o.TierModel(ph.Tier)
	}
	t.Text = intake.TurnFor(p.res, p.next, t.Model != "")
	if d, ok := p.decisions[ph.Role]; ok && !ph.Elicit {
		t.Text = intake.WithDecisions(t.Text, d.e, d.answers)
		delete(p.decisions, ph.Role)
	}
	intake.ClearElicitation(p.o.Root, ph.ElicitFile)
	p.model = t.Model
	p.next++
	return t
}

// Ended takes how the running phase's turn ended, and records it. What an
// elicitation left is returned, for Decide; nil when it left nothing. A phase
// that failed ends the plan.
func (p *Plan) Ended(d engine.Done, failure error) (*intake.Elicitation, error) {
	ph := p.Last()
	rp := runs.Phase{Role: ph.Role, Tier: string(ph.Tier), Model: p.model, Why: ph.Why, TierWhy: ph.TierWhy,
		Seconds: d.Duration.Seconds(), CostUSD: d.CostUSD, OK: failure == nil}
	if failure != nil {
		rp.Error = failure.Error()
		p.record(rp)
		p.outcome = runs.OutcomeFailed
		return nil, failure
	}
	if !ph.Elicit {
		p.record(rp)
		return nil, nil
	}
	e, err := intake.ReadElicitation(p.o.Root, ph.ElicitFile)
	if err != nil || e == nil {
		p.record(rp)
		if err != nil {
			p.outcome = runs.OutcomeFailed
		}
		return nil, err
	}
	rp.Asked = len(e.Questions)
	p.open, p.asked = e, &rp
	return e, nil
}

// Decide takes the person's answers to what the elicitation left: what is
// not answered goes on its recommendation, written down as assumed.
func (p *Plan) Decide(answers map[string]string) {
	if p.open == nil {
		return
	}
	for _, q := range p.open.Questions {
		if strings.TrimSpace(answers[q.ID]) == "" {
			p.asked.Assumed++
		}
	}
	p.decisions[p.Last().Role] = decided{p.open, answers}
	p.record(*p.asked)
	p.open, p.asked = nil, nil
}

// Review reports whether the plan stops for the person after the phase that
// just ran: what the next ones build rests on its document.
func (p *Plan) Review() bool {
	return p.More() && (p.Last().ReviewAfter || intake.ApprovalAfter(p.res, p.next-1))
}

// Approve seals what the person approved at a review stop and returns the
// documents sealed; an error is a contract that does not pass, and the plan
// does not go on.
func (p *Plan) Approve() ([]string, error) {
	return intake.SealContract(p.o.Root, p.res, p.next-1)
}

// Handoff passes what comes next to the loop: the build and the phases its
// flow holds are not turns of the plan.
func (p *Plan) Handoff() {
	p.begin()
	if _, last, ok := Build(p.res.Plan, p.next); ok {
		p.built, p.next = p.Next(), last+1
	}
}

// Delivered takes how the loop's delivery ended, and reports whether the plan
// goes on: only past an accepted one. A delivery the person stopped is a
// context.Canceled.
func (p *Plan) Delivered(flow, outcome string, usd float64, err error) bool {
	ok := err == nil && outcome == "accepted"
	rp := runs.Phase{Role: "gofi run", Tier: string(p.built.Tier), Why: flow, CostUSD: usd, OK: ok}
	if err != nil {
		rp.Error = err.Error()
	}
	p.record(rp)
	p.verdict = outcome
	switch {
	case errors.Is(err, context.Canceled):
		p.outcome = runs.OutcomeStopped
	case err != nil:
		p.outcome = runs.OutcomeFailed
	case !ok:
		p.outcome = runs.OutcomeEscalated
	}
	return ok
}

// Complete says the plan ran to its end.
func (p *Plan) Complete() { p.outcome = runs.OutcomeDone }

// Fail says the plan could not go on.
func (p *Plan) Fail() { p.outcome = runs.OutcomeFailed }

// Close ends the record with how the plan ended: stopped by the person,
// unless it was said otherwise.
func (p *Plan) Close() {
	if p.asked != nil {
		p.record(*p.asked) // left without an answer
		p.open, p.asked = nil, nil
	}
	if p.rec != nil {
		_ = p.rec.Finish(p.outcome, p.verdict)
		p.rec = nil
	}
}

func (p *Plan) record(rp runs.Phase) {
	if p.rec != nil {
		_ = p.rec.Phase(rp)
	}
}
