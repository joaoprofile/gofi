package loop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures and fakes the test role writes are code by their name, and
// its tests do not compile without them: a file it makes stays — undone, a
// run paid for tests no repair could fix (0004, §2.5). What it changes in
// the code that was there is still undone, and what it made is a test of
// the run from then on: the implementation does not change it, and a finding
// in it is the test role's to fix.
func TestTheTestRoleKeepsTheSupportItWrites(t *testing.T) {
	w := layeredWorld(t)
	w.runner.IsSource = func(f string) bool { return strings.HasSuffix(f, ".go") }
	const (
		code     = "backend/pedidos/service/service.go"
		fixtures = "backend/pedidos/pedidostest/fixtures.go"
	)
	put := func(rel, body string) step {
		return func(Turn) {
			p := filepath.Join(w.root, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(body), 0o644)
		}
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(rel)))
		return string(b)
	}
	all := func(steps ...step) step {
		return func(t Turn) {
			for _, s := range steps {
				s(t)
			}
		}
	}
	put(code, "código\n")(Turn{})
	w.agent.steps["test"] = []step{all(
		put(fixtures, "fixtures do gofi-test\n"),
		put("backend/pedidos/service/service_test.go", "teste\n"),
		put(code, "código do gofi-test\n"),
	)}
	// A failing test sends the work back: the implementer that then changes
	// the fixtures is undone, as with any test.
	w.sensors.results = []SensorResult{{Failed: []string{"test"}, Findings: []SensorFinding{
		{Stage: "test", Rule: "TestTotal", Severity: "blocker", Message: "TestTotal falhou"}}}, {}}
	w.agent.steps["implement"] = []step{nil, nil, nil, put(fixtures, "fixtures do eng\n")}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s := w.run(t)
	if s.Outcome != "accepted" {
		t.Fatalf("outcome %s, path %s", s.Outcome, path(t, w.root))
	}
	if got := read(fixtures); got != "fixtures do gofi-test\n" {
		t.Errorf("the fixtures: %q", got)
	}
	if got := read(code); got != "código\n" {
		t.Errorf("the test role's change to the code stayed: %q", got)
	}
	if len(s.TestSupport) != 1 || s.TestSupport[0] != fixtures {
		t.Errorf("test support: %v", s.TestSupport)
	}
	kept, undone := false, false
	evs, _ := Events(w.root, "r-1")
	for _, e := range evs {
		if e.Ev != "guard" || !strings.Contains(e.Why, fixtures) {
			continue
		}
		switch {
		case e.To == "gofi-test" && strings.HasPrefix(e.Why, "mantido"):
			kept = true
		case e.To != "gofi-test" && strings.HasPrefix(e.Why, "desfeito"):
			undone = true
		}
	}
	if !kept || !undone {
		t.Errorf("the log: kept %v, the implementer undone %v", kept, undone)
	}

	// What the audit finds in the fixtures is the test role's, as in a test.
	open := &State{TestSupport: []string{fixtures}, Tested: true, Open: []Finding{{File: "./" + fixtures}}}
	if !w.runner.testsOnly(open) || !w.runner.testsDue(open) {
		t.Error("a finding in the fixtures did not go to the test role")
	}
	open.Open = append(open.Open, Finding{File: code})
	if w.runner.testsOnly(open) {
		t.Error("a finding in the code went to the test role alone")
	}
}
