package loop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

const filledInterface = "# Design\n\n## Interface\n\n> nota\n\n| Tela ou rota | Requisitos | Estados | Componentes | API que consome |\n|---|---|---|---|---|\n| Pedidos — /pedidos | REQ-01 | vazio, erro | Table | GET /pedidos |\n\n## Mapa de requisitos\n"

// fakeForks forks into an empty folder, and joins what is under frontend/.
type fakeForks struct {
	t     *testing.T
	root  string
	err   error
	forks int
	gone  int
	clash []string
}

type fakeFork struct {
	f   *fakeForks
	dir string
}

func (f *fakeForks) Fork(context.Context, string) (Fork, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.forks++
	return &fakeFork{f, f.t.TempDir()}, nil
}

func (k *fakeFork) Dir() string { return k.dir }
func (k *fakeFork) Discard()    { k.f.gone++ }
func (k *fakeFork) Join(_ context.Context, foreign func(string) bool) ([]string, []string, error) {
	var brought []string
	_ = filepath.WalkDir(k.dir, func(p string, d os.DirEntry, _ error) error {
		rel, _ := filepath.Rel(k.dir, p)
		if d.IsDir() || foreign(rel) || strings.HasPrefix(rel, ".gofi") {
			return nil
		}
		b, _ := os.ReadFile(p)
		put(k.f.t, filepath.Join(k.f.root, rel), string(b))
		brought = append(brought, rel)
		return nil
	})
	return brought, k.f.clash, nil
}

func put(t *testing.T, p, body string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fullStack is a world whose change touches a backend and a screen, with the
// design that says what the screen consumes.
func fullStack(t *testing.T, design string) (*world, *fakeForks) {
	t.Helper()
	w := newWorld(t)
	dir := "specs/pedidos/changes/criar-pedidos"
	put(t, filepath.Join(w.root, dir, "proposal.md"), "# P\n\nx\n")
	put(t, filepath.Join(w.root, dir, "design.md"), design)
	f := &fakeForks{t: t, root: w.root}
	w.runner.Facts = role.Facts{"change.surface(backend)": true, "change.surface(web)": true}
	w.runner.Forks = f
	for i := range w.runner.Roles { // as the installed contract says
		if w.runner.Roles[i].Name == "gofi-eng" {
			w.runner.Roles[i].Contract.Layer = "domain"
		}
	}
	w.runner.Surface = func(p string) string {
		switch {
		case strings.HasPrefix(p, "backend/") && strings.HasSuffix(p, ".go"):
			return "backend"
		case strings.HasPrefix(p, "frontend/") && strings.HasSuffix(p, ".tsx"):
			return "web"
		}
		return ""
	}
	w.runner.IsTest = func(p string) bool { return strings.HasSuffix(p, "_test.go") }
	w.runner.IsSource = func(p string) bool { return w.runner.Surface(p) != "" }
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	return w, f
}

func turnOf(w *world, name string) *Turn {
	for i := range w.agent.turns {
		if w.agent.turns[i].Role == name {
			return &w.agent.turns[i]
		}
	}
	return nil
}

func why(t *testing.T, root, ev string) string {
	t.Helper()
	evs, _ := Events(root, "r-1")
	for _, e := range evs {
		if e.Ev == ev {
			return e.Why
		}
	}
	return ""
}

// The backend and the screen are written at the same time, each in a tree of
// its own; the run goes on from both, its account the sum of the two.
func TestTheBackendAndTheScreenAreWrittenAtOnce(t *testing.T) {
	w, f := fullStack(t, filledInterface)
	// Each waits for the other to be running: one after another, both time
	// out and the run fails.
	back, screen := make(chan bool), make(chan bool)
	meet := func(mine, other chan bool) {
		close(mine)
		select {
		case <-other:
		case <-time.After(5 * time.Second):
			t.Error("the other side never started")
		}
	}
	w.agent.steps["implement/gofi-eng"] = []step{func(Turn) {
		meet(back, screen)
		put(t, filepath.Join(w.root, "backend/a.go"), "a")
		put(t, filepath.Join(w.root, "frontend/Stray.tsx"), "not mine")
	}}
	w.agent.steps["implement/gofi-ui"] = []step{func(tn Turn) {
		meet(screen, back)
		put(t, filepath.Join(tn.Dir, "frontend/App.tsx"), "tela")
		put(t, filepath.Join(tn.Dir, "backend/b.go"), "not mine")
	}}
	s := w.run(t)
	if s.Outcome != "accepted" || path(t, w.root) != "implement sense audit policy accepted" {
		t.Fatalf("outcome %s, path %s", s.Outcome, path(t, w.root))
	}
	if f.forks != 1 || f.gone != 1 {
		t.Errorf("forks %d, discarded %d", f.forks, f.gone)
	}
	for file, want := range map[string]bool{"backend/a.go": true, "frontend/App.tsx": true, "backend/b.go": false, "frontend/Stray.tsx": false} {
		if _, err := os.Stat(filepath.Join(w.root, file)); (err == nil) != want {
			t.Errorf("%s in the run's tree: %v", file, err == nil)
		}
	}
	eng, ui := turnOf(w, "gofi-eng"), turnOf(w, "gofi-ui")
	if eng.Side != "backend" || ui.Side != "ui" || ui.Dir == w.root || eng.Dir == ui.Dir {
		t.Errorf("eng %s in %s, ui %s in %s", eng.Side, eng.Dir, ui.Side, ui.Dir)
	}
	if !strings.Contains(ui.Prompt, "§Interface do design") || strings.Contains(eng.Prompt, strings.TrimSpace(besideBrief)) {
		t.Error("only the screen's turn is told where the API is")
	}
	agents, _ := Agents(w.root, "r-1")
	ids := map[string]bool{}
	for _, a := range agents {
		ids[a.ID] = true
	}
	if len(ids) != 3 || s.Iter != 3 || s.CostUSD < 0.0299 || s.CostUSD > 0.0301 {
		t.Errorf("agents %v, iter %d, cost %v", ids, s.Iter, s.CostUSD)
	}
	if !strings.Contains(why(t, w.root, "join"), "1 arquivos de gofi-ui") {
		t.Errorf("join: %s", why(t, w.root, "join"))
	}
}

// One after the other, as before, when the screen has to wait: nothing says
// what it consumes, the project asks for it, or the tree cannot be forked.
func TestTheScreenWaitsWhenItHasTo(t *testing.T) {
	for name, set := range map[string]func(*world, *fakeForks){
		"serial":  func(w *world, _ *fakeForks) { w.runner.Serial = true },
		"no fork": func(_ *world, f *fakeForks) { f.err = errors.New("git does not hold .claude") },
		"template": func(w *world, _ *fakeForks) {
			put(t, filepath.Join(w.root, "specs/pedidos/changes/criar-pedidos/design.md"), strings.Replace(filledInterface, "GET /pedidos", "{operação de §Contratos}", 1))
		},
		"no interface": func(w *world, _ *fakeForks) {
			put(t, filepath.Join(w.root, "specs/pedidos/changes/criar-pedidos/design.md"), "# Design\n")
		},
	} {
		w, f := fullStack(t, filledInterface)
		set(w, f)
		s := w.run(t)
		if s.Outcome != "accepted" || f.forks != 0 || len(w.agent.turns) != 3 || w.agent.turns[0].Role != "gofi-eng" || w.agent.turns[1].Role != "gofi-ui" || w.agent.turns[1].Side != "" {
			t.Errorf("%s: outcome %s, forks %d, turns %d", name, s.Outcome, f.forks, len(w.agent.turns))
		}
	}
}

// A plan with a task of one side waiting for one of the other is done in
// its order.
func TestAPlanThatCrossesTheSidesIsInOrder(t *testing.T) {
	p := &Plan{Tasks: []Task{{ID: "T1", Layer: "data"}, {ID: "T2", Layer: "api", Depends: []string{"T1"}}, {ID: "T3", Layer: "ui"}}}
	if p.crosses() {
		t.Error("nothing crosses")
	}
	p.Tasks[2].Depends = []string{"T2"}
	if !p.crosses() {
		t.Error("the screen waits for the API")
	}
}

// What one side left undone is what runs again: the other, done, is not
// paid twice — after an error and after a question alike.
func TestOnlyTheSideThatStoppedRunsAgain(t *testing.T) {
	w, _ := fullStack(t, filledInterface)
	w.agent.steps["implement/gofi-ui"] = []step{func(tn Turn) { block(tn.Dir)(tn) }, nil}
	s := w.run(t)
	var ran []string
	for _, tn := range w.agent.turns {
		ran = append(ran, tn.Role)
	}
	slices.Sort(ran[:2])
	if s.Outcome != "accepted" || strings.Join(ran, " ") != "gofi-eng gofi-ui gofi-ui gofi-qa" {
		t.Fatalf("outcome %s, ran %v", s.Outcome, ran)
	}
	if again := w.agent.turns[2]; !strings.Contains(again.Prompt, "Arredonda? → sim") || again.Side != "" {
		t.Errorf("the screen's second turn: side %q\n%s", again.Side, again.Prompt)
	}
	if s.Left != nil || s.LeftAt != "" {
		t.Errorf("left %v at %q", s.Left, s.LeftAt)
	}
}

// Both sides may stop on a question: the person answers once, and each
// question is its own.
func TestTheQuestionsOfBothSidesAreAskedTogether(t *testing.T) {
	w, _ := fullStack(t, filledInterface)
	gate := &says{answer: "sim"}
	w.runner.Gate = gate
	w.agent.steps["implement/gofi-eng"] = []step{block(w.root), nil}
	w.agent.steps["implement/gofi-ui"] = []step{func(tn Turn) { block(tn.Dir)(tn) }, nil}
	s := w.run(t)
	if s.Outcome != "accepted" || len(gate.asked) != 1 {
		t.Fatalf("outcome %s, asked %d", s.Outcome, len(gate.asked))
	}
	var ids []string
	for _, q := range gate.asked[0].Questions {
		ids = append(ids, q.ID)
	}
	if strings.Join(ids, ",") != "q1,ui-q1" {
		t.Errorf("questions %v", ids)
	}
	agents, _ := Agents(w.root, "r-1")
	for _, a := range agents {
		if a.Status != AgentDone {
			t.Errorf("%s is %s", a.ID, a.Status)
		}
	}
}

// failing is an agent whose turns of a role fail until it is mended.
type failing struct {
	*fakeAgent
	role string
}

func (f *failing) Run(ctx context.Context, t Turn) (TurnResult, error) {
	res, err := f.fakeAgent.Run(ctx, t)
	if t.Role == f.role {
		err = errors.New("the engine went away")
	}
	return res, err
}

// A side that fails does not lose the other's work, nor its own: what was
// written is in the run's tree, and the run resumed does the rest.
func TestAFailedSideLeavesTheOthersWork(t *testing.T) {
	w, _ := fullStack(t, filledInterface)
	agent := &failing{w.agent, "gofi-ui"}
	w.runner.Agent = agent
	w.agent.steps["implement/gofi-eng"] = []step{func(Turn) { put(t, filepath.Join(w.root, "backend/a.go"), "a") }}
	w.agent.steps["implement/gofi-ui"] = []step{func(tn Turn) { put(t, filepath.Join(tn.Dir, "frontend/Half.tsx"), "half") }}
	s, err := w.runner.Start(context.Background(), "r-1", "criar-pedidos", "pedidos")
	if err == nil || s.LeftAt != "implement" || !slices.Equal(s.Left, []string{"gofi-ui"}) {
		t.Fatalf("err %v, left %v at %q", err, s.Left, s.LeftAt)
	}
	for _, f := range []string{"backend/a.go", "frontend/Half.tsx"} {
		if _, err := os.Stat(filepath.Join(w.root, f)); err != nil {
			t.Errorf("%s is lost", f)
		}
	}
	agent.role = ""
	s, err = w.runner.Resume(context.Background(), "r-1")
	if err != nil || s.Outcome != "accepted" || len(w.agent.turns) != 4 || w.agent.turns[2].Role != "gofi-ui" {
		t.Errorf("resumed: %v, %s, %d turns", err, s.Outcome, len(w.agent.turns))
	}
}

// With no plan, work that goes back goes to the side it is in.
func TestReworkGoesToTheSideItIsIn(t *testing.T) {
	w, f := fullStack(t, filledInterface)
	w.sensors.results = []SensorResult{{Failed: []string{"test"}, Findings: []SensorFinding{{Stage: "test", File: "backend/a_test.go", Severity: "blocker", Message: "m"}}}, {}}
	s := w.run(t)
	if s.Outcome != "accepted" || f.forks != 1 || len(w.agent.turns) != 4 || w.agent.turns[2].Role != "gofi-eng" {
		t.Errorf("outcome %s, forks %d, turns %d", s.Outcome, f.forks, len(w.agent.turns))
	}
	// One that cannot be placed is everyone's.
	w, _ = fullStack(t, filledInterface)
	w.sensors.results = []SensorResult{{Failed: []string{"test"}, Findings: []SensorFinding{{Stage: "test", Severity: "blocker", Message: "m"}}}, {}}
	if w.run(t); len(w.agent.turns) != 5 {
		t.Errorf("unplaced: %d turns", len(w.agent.turns))
	}
}

// What every stage refused comes in one round: a failing test takes the
// rest along to the implementation, and each role is told its own part.
func TestEachRoleIsToldWhatItFixes(t *testing.T) {
	all := SensorResult{Failed: []string{"static", "test", "trace"}, Findings: []SensorFinding{
		{Stage: "static", File: "backend/a.go", Severity: "blocker", Message: "unusedvar"},
		{Stage: "test", File: "backend/a_test.go", Severity: "blocker", Message: "gotwant"},
		{Stage: "trace", Rule: "gofi:tests pedidos/REQ-01.1", Severity: "blocker", Message: "untested"}}}
	w := newWorld(t)
	w.sensors.results = []SensorResult{all, {}}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	if s := w.run(t); s.Outcome != "accepted" || path(t, w.root) != "implement sense implement sense audit policy accepted" {
		t.Errorf("outcome %s, path %s", s.Outcome, path(t, w.root))
	}
	for stage, want := range map[string]string{"implement": "unusedvar gotwant", "repair": "unusedvar", "test": "untested"} {
		got := DefaultBrief(role.Role{Name: "x", Contract: role.Contract{Stage: stage}}, &State{Sensor: &all}, "e.json")
		for _, msg := range []string{"unusedvar", "gotwant", "untested"} {
			if strings.Contains(got, msg) != strings.Contains(want, msg) {
				t.Errorf("%s: %s is there: %v", stage, msg, strings.Contains(got, msg))
			}
		}
	}
}

// A question is kept in the shape the gate reads.
func TestTheJoinedQuestionIsReadable(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	e := intake.Elicitation{Questions: []intake.ElicitQuest{{ID: "q1", Text: "Cor?"}}}
	data, _ := json.Marshal(e)
	put(t, filepath.Join(dir, "e.json"), string(data))
	s := &State{}
	if err := (&Runner{Root: root}).joinQuestions(s, &State{}, &State{Blocked: true, Elicit: "e.json", BlockedBy: "implement-2"}, dir); err != nil {
		t.Fatal(err)
	}
	got, err := intake.ReadElicitation(root, s.Elicit)
	if err != nil || got == nil || got.Questions[0].ID != "q1" || s.BlockedBy != "implement-2" {
		t.Errorf("%+v, %v, %+v", got, err, s)
	}
}

// cutShort is the sensors of a run stopped while they ran: what was killed
// reads as failed.
type cutShort struct {
	stop context.CancelFunc
	cut  bool
}

func (c *cutShort) Run(context.Context, []string) SensorResult {
	if c.cut {
		return SensorResult{}
	}
	c.cut = true
	c.stop()
	return SensorResult{Failed: []string{"build", "test"}}
}

// A run stopped in the middle of its sensors has nothing to repair: resumed,
// it senses again.
func TestSensorsCutShortAreNotAFailure(t *testing.T) {
	w := newWorld(t)
	ctx, stop := context.WithCancel(context.Background())
	w.runner.Sensors = &cutShort{stop: stop}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s, err := w.runner.Start(ctx, "r-1", "criar-pedidos", "pedidos")
	if !errors.Is(err, context.Canceled) || s.Node != "sense" || len(s.SensorFailures) != 0 {
		t.Fatalf("err %v, at %q, failures %v", err, s.Node, s.SensorFailures)
	}
	s, err = w.runner.Resume(context.Background(), "r-1")
	if err != nil || s.Outcome != "accepted" || len(w.agent.turns) != 2 {
		t.Errorf("resumed: %v, %s, %d turns", err, s.Outcome, len(w.agent.turns))
	}
}
