package conduct

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/runs"
)

const elicitFile = ".gofi/elicit/catalog-gofi-spec.json"

// specAndBuild is a spec prepared by its elicitation, then built, audited and
// documented.
func specAndBuild() *intake.Result {
	return &intake.Result{Request: "especifique o catálogo", Brief: "# Pedido montado\n",
		Plan: []intake.Phase{
			{Role: "gofi-spec", Tier: host.Standard, Base: host.Deep, Elicit: true, ElicitFile: elicitFile, Turn: "elicite", RoleTurn: "elicite"},
			{Role: "gofi-spec", Produces: "spec", Tier: host.Deep, Base: host.Deep, Turn: "/gofi-spec escreva"},
			{Role: "gofi-eng", Produces: "code", Tier: host.Deep, Base: host.Standard},
			{Role: "gofi-qa", Produces: "audit", Tier: host.Standard, Base: host.Standard},
			{Role: "gofi-doc", Produces: "docs", Tier: host.Light, Base: host.Light},
		}}
}

func started(t *testing.T, res *intake.Result) (*Plan, string) {
	t.Helper()
	root := t.TempDir()
	return New(res, Options{Root: root, Front: "chat", TierModel: func(t host.Tier) string { return "m-" + string(t) }}), root
}

func leaves(t *testing.T, root, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(elicitFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const twoQuestions = `{"schema":"gofi.elicit/v1","questions":[
	{"id":"list","text":"Listagem paginada?","options":["simples","paginada"],"recommended":"paginada","why":"sem limite"},
	{"id":"cache","text":"Cache?","options":["não","sim"],"recommended":"não","why":"muda sempre"}],"derived":[]}`

var turn = engine.Done{Duration: time.Second, CostUSD: 0.5}

// A plan goes from the elicitation to the documentation: the decisions reach
// the role, the spec stops for the person, the build and its audit are one
// handoff, and all of it is on record.
func TestAPlanIsCarriedToItsEnd(t *testing.T) {
	p, root := started(t, specAndBuild())
	leaves(t, root, "de uma execução anterior")

	// The elicitation runs as the role, on the tier it was given; what an
	// earlier one left is not read as this one's.
	el := p.Turn(true)
	if el.Model != "m-standard" || el.Text != "elicite" || p.At() != 1 {
		t.Fatalf("elicitation = %+v at %d", el, p.At())
	}
	if _, err := os.Stat(filepath.Join(root, elicitFile)); !os.IsNotExist(err) {
		t.Error("the last elicitation is still there")
	}
	leaves(t, root, twoQuestions)
	left, err := p.Ended(turn, nil)
	if err != nil || left == nil || len(left.AsQuestions()) != 2 {
		t.Fatalf("left = %+v, %v", left, err)
	}
	p.Decide(map[string]string{"list": "simples"})
	if p.Review() {
		t.Error("the plan stops for review before the spec is written")
	}

	// The role runs on its skill's own model.
	spec := p.Turn(true)
	if spec.Model != "" || !strings.Contains(spec.Text, "Listagem paginada? → simples") || !strings.Contains(spec.Text, "Cache? → não (assumido") {
		t.Errorf("spec = %+v", spec)
	}
	if left, err := p.Ended(turn, nil); left != nil || err != nil {
		t.Errorf("a phase that wrote left %+v, %v", left, err)
	}
	if !p.Review() || p.Next().Role != "gofi-eng" {
		t.Error("the plan must stop after the spec")
	}
	if sealed, err := p.Approve(); err != nil || len(sealed) != 0 {
		t.Errorf("sealed %v, %v: the plan names no context", sealed, err)
	}

	flow, ok := p.Flow()
	if !ok || flow != "delivery" {
		t.Fatalf("flow %q, %v", flow, ok)
	}
	p.Handoff()
	if !p.Delivered(flow, "accepted", 2, nil) || p.Next().Role != "gofi-doc" {
		t.Errorf("after the delivery comes %+v", p.Next())
	}
	if docs := p.Turn(true); docs.Model != "" {
		t.Errorf("the docs run on %q", docs.Model)
	}
	_, _ = p.Ended(turn, nil)
	if p.More() || p.Review() {
		t.Error("the plan is over")
	}
	file := p.Record()
	p.Complete()
	p.Close()

	r, err := runs.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != runs.OutcomeDone || r.Verdict != "accepted" || r.Surface != "chat" || r.CostUSD != 3.5 || len(r.Phases) != 4 {
		t.Fatalf("record = %+v", r)
	}
	if e := r.Phases[0]; e.Asked != 2 || e.Assumed != 1 || e.Model != "m-standard" {
		t.Errorf("elicitation on record = %+v", e)
	}
	if d := r.Phases[2]; d.Role != "gofi run" || d.Tier != "deep" || d.Why != "delivery" || !d.OK {
		t.Errorf("delivery on record = %+v", d)
	}
}

// A session that cannot change its model invokes the skill: raised or not,
// the role's text goes only with the role's model.
func TestAPhaseIsRaisedOnlyWhereTheModelCanChange(t *testing.T) {
	res := &intake.Result{Plan: []intake.Phase{{Role: "gofi-doc", Produces: "docs", Tier: host.Standard, Base: host.Light, Turn: "/gofi-doc", RoleTurn: "como o papel"}}}
	if got := New(res, Options{TierModel: func(host.Tier) string { return "m" }}).Turn(false); got.Model != "" || got.Text != "/gofi-doc" {
		t.Errorf("turn = %+v", got)
	}
	if got := New(res, Options{}).Turn(true); got.Model != "" || got.Text != "/gofi-doc" {
		t.Errorf("with no tier's model: %+v", got)
	}
}

// How a plan that did not get to its end is on record.
func TestHowAPlanEnds(t *testing.T) {
	deliver := func(outcome string, err error) func(*Plan, string) {
		return func(p *Plan, _ string) {
			p.Handoff()
			if p.Delivered("delivery", outcome, 0, err) {
				panic("accepted")
			}
		}
	}
	build := []intake.Phase{{Role: "gofi-eng", Produces: "code", Tier: host.Standard, Base: host.Standard}}
	for name, c := range map[string]struct {
		plan    []intake.Phase
		step    func(*Plan, string)
		outcome string
		asked   int
	}{
		"a phase fails": {specAndBuild().Plan, func(p *Plan, _ string) {
			p.Turn(true)
			if _, err := p.Ended(turn, errors.New("boom")); err == nil {
				panic("no error")
			}
		}, runs.OutcomeFailed, 0},
		"an elicitation nobody reads": {specAndBuild().Plan, func(p *Plan, root string) {
			p.Turn(true)
			leaves(t, root, "{")
			if _, err := p.Ended(turn, nil); err == nil {
				panic("no error")
			}
		}, runs.OutcomeFailed, 0},
		"left at a question": {specAndBuild().Plan, func(p *Plan, root string) {
			p.Turn(true)
			leaves(t, root, twoQuestions)
			_, _ = p.Ended(turn, nil)
		}, runs.OutcomeStopped, 2},
		"a delivery not accepted":       {build, deliver("impasse", nil), runs.OutcomeEscalated, 0},
		"a delivery that did not run":   {build, deliver("", errors.New("boom")), runs.OutcomeFailed, 0},
		"a delivery the person stopped": {build, deliver("", context.Canceled), runs.OutcomeStopped, 0},
	} {
		p, root := started(t, &intake.Result{Request: "x", Plan: c.plan})
		c.step(p, root)
		file := p.Record()
		p.Close()
		r, err := runs.Load(file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Outcome != c.outcome || len(r.Phases) != 1 || r.Phases[0].Asked != c.asked {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// The build and the audit its flow holds are one delivery; an elicitation is
// a turn, whatever its role builds.
func TestWhatTheLoopDelivers(t *testing.T) {
	plan := specAndBuild().Plan
	if flow, last, ok := Build(plan, 2); !ok || flow != "delivery" || last != 3 {
		t.Errorf("build = %q to %d, %v", flow, last, ok)
	}
	for _, i := range []int{0, 1, 4, 5} {
		if _, _, ok := Build(plan, i); ok {
			t.Errorf("phase %d is the loop's", i)
		}
	}
	if _, _, ok := Build([]intake.Phase{{Role: "gofi-eng", Produces: "code", Elicit: true}}, 0); ok {
		t.Error("an elicitation is the loop's")
	}
}
