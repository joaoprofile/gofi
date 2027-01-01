package loop

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/role"
)

var chart = Dependency{Manifest: "frontend/package.json", Name: "recharts", Spec: "^2.1.0", Layer: role.LayerUI}

// fakeDependencies says what each look at the tree finds, and how each
// install goes.
type fakeDependencies struct {
	added     [][]Dependency
	results   []SensorResult
	installed []string
}

func (f *fakeDependencies) Added(context.Context) []Dependency {
	if len(f.added) == 0 {
		return nil
	}
	a := f.added[0]
	if len(f.added) > 1 {
		f.added = f.added[1:]
	}
	return a
}

func (f *fakeDependencies) Install(_ context.Context, m string) SensorResult {
	f.installed = append(f.installed, m)
	if len(f.results) == 0 {
		return SensorResult{Timings: []StageTime{{Stage: StageDependencies, Seconds: 2}}}
	}
	r := f.results[0]
	f.results = f.results[1:]
	return r
}

// says is a person who answers every question of the gate the same way.
type says struct {
	answer string
	asked  []Question
}

func (g *says) Ask(_ context.Context, q Question) (map[string]string, bool) {
	g.asked = append(g.asked, q)
	out := map[string]string{}
	for _, x := range q.Questions {
		out[x.ID] = g.answer
	}
	return out, g.answer != "nobody"
}

// Approved, a dependency is installed before the sensors, asked once and
// installed once, and no agent runs again for it.
func TestAnApprovedDependencyIsInstalledAndNoAgentRunsAgain(t *testing.T) {
	w := newWorld(t)
	deps, gate := &fakeDependencies{added: [][]Dependency{{chart}}}, &says{answer: depInstall}
	w.runner.Dependencies, w.runner.Gate = deps, gate
	w.sensors.results = []SensorResult{{Failed: []string{"test"}, Findings: []SensorFinding{{Stage: "test", Severity: "blocker", Message: "m"}}}, {}}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s := w.run(t)
	if s.Outcome != "accepted" || path(t, w.root) != "implement sense implement sense audit policy accepted" {
		t.Errorf("outcome %s, path %s", s.Outcome, path(t, w.root))
	}
	if len(gate.asked) != 1 || len(deps.installed) != 1 || s.Dependencies[0].State != DepInstalled {
		t.Errorf("asked %d, installed %v, state %+v", len(gate.asked), deps.installed, s.Dependencies)
	}
	if s.Sensed[StageDependencies].Seconds != 2 {
		t.Errorf("the install's time is not in the run's: %+v", s.Sensed)
	}
	if q := gate.asked[0].Questions[0]; !strings.Contains(q.Text, "frontend/package.json: recharts@^2.1.0") || q.Options[0] != depRefuse {
		t.Errorf("question = %+v", q)
	}
}

// Refused — or anything but the word that installs — nothing is installed
// and the role is told to do without it; still there, it is refused again
// without asking.
func TestARefusedDependencyGoesBackToWhoAddedIt(t *testing.T) {
	for _, answer := range []string{depRefuse, ""} {
		w := newWorld(t)
		deps, gate := &fakeDependencies{added: [][]Dependency{{chart}, {chart}, nil}}, &says{answer: answer}
		w.runner.Dependencies, w.runner.Gate = deps, gate
		w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
		s := w.run(t)
		if s.Outcome != "accepted" || path(t, w.root) != "implement sense implement sense implement sense audit policy accepted" {
			t.Errorf("outcome %s, path %s", s.Outcome, path(t, w.root))
		}
		if len(gate.asked) != 1 || len(deps.installed) != 0 {
			t.Errorf("asked %d, installed %v", len(gate.asked), deps.installed)
		}
		if !strings.Contains(w.agent.turns[1].Prompt, "recusou a dependência recharts@^2.1.0") {
			t.Errorf("the turn does not say what was refused:\n%s", w.agent.turns[1].Prompt)
		}
	}
}

// With nobody to answer, the run stops at the sensors, paying no turn, and
// resumed it asks again.
func TestAnUnansweredDependencyStopsTheRunToBeResumed(t *testing.T) {
	w := newWorld(t)
	deps := &fakeDependencies{added: [][]Dependency{{chart}}}
	w.runner.Dependencies, w.runner.Gate = deps, &says{answer: "nobody"}
	if _, err := w.runner.Start(context.Background(), "r-1", "criar-pedidos", "pedidos"); err == nil || !strings.Contains(err.Error(), "--resume r-1") {
		t.Fatalf("err = %v", err)
	}
	if len(w.agent.turns) != 1 || len(deps.installed) != 0 {
		t.Errorf("turns %d, installed %v", len(w.agent.turns), deps.installed)
	}
	w.runner.Gate = &says{answer: depInstall}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s, err := w.runner.Resume(context.Background(), "r-1")
	if err != nil || s.Outcome != "accepted" || len(deps.installed) != 1 {
		t.Errorf("resumed: %v, %+v, installed %v", err, s, deps.installed)
	}
}

// An install that fails is the role's to fix, and the same approval stands
// for the next try.
func TestAFailedInstallIsAFinding(t *testing.T) {
	w := newWorld(t)
	deps := &fakeDependencies{added: [][]Dependency{{chart}}, results: []SensorResult{{Failed: []string{StageDependencies},
		Findings: []SensorFinding{{Stage: StageDependencies, File: chart.Manifest, Severity: "blocker", Message: "E404 recharts"}}}}}
	gate := &says{answer: depInstall}
	w.runner.Dependencies, w.runner.Gate = deps, gate
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s := w.run(t)
	if s.Outcome != "accepted" || len(gate.asked) != 1 || len(deps.installed) != 2 || !strings.Contains(w.agent.turns[1].Prompt, "E404 recharts") {
		t.Errorf("outcome %s, asked %d, installed %v", s.Outcome, len(gate.asked), deps.installed)
	}
}

// A screen's refused dependency is the screen's role's alone: no layer of
// the backend is paid to run again, whether or not the plan has its task.
func TestARefusedDependencyDispatchesOnlyItsLayer(t *testing.T) {
	r := &Runner{Facts: role.Facts{"change.surface(backend)": true, "change.surface(web)": true}}
	d := chart
	d.State = DepRefused
	s := &State{Dependencies: []Dependency{d}, Sensor: &SensorResult{Failed: []string{StageDependencies},
		Findings: []SensorFinding{{Stage: StageDependencies, File: d.Manifest, Severity: "blocker", Message: "m"}}}}
	for _, layers := range [][]string{{"domain", "api", "ui"}, {"domain", "api"}} {
		s.Plan = &Plan{}
		for _, l := range layers {
			s.Plan.Tasks = append(s.Plan.Tasks, Task{ID: l, Layer: l, Files: []string{l + "/x"}})
		}
		f := r.facts(s)
		if !f["layer(ui)"] || f["layer(domain)"] || f["layer(api)"] {
			t.Errorf("plan %v: facts %v", layers, f)
		}
	}
}

// A run that takes up another's work has its answers, and installs again in
// its own tree what was approved.
func TestTakenUpWorkKeepsTheAnswers(t *testing.T) {
	a, b := chart, chart
	a.State, b.Name, b.State = DepInstalled, "d3", DepRefused
	s := &State{}
	s.TakeUp(&State{Dependencies: []Dependency{a, b}}, "sense")
	if got := []string{s.Dependencies[0].State, s.Dependencies[1].State}; !slices.Equal(got, []string{DepApproved, DepRefused}) {
		t.Errorf("states %v", got)
	}
}

// What an agent wrote in a manifest never reaches the terminal raw.
func TestADependencyIsShownEscaped(t *testing.T) {
	if got := (Dependency{Name: "x\x1b[2J\n", Spec: "1"}).String(); strings.ContainsAny(got, "\x1b\n") {
		t.Errorf("%q", got)
	}
}
