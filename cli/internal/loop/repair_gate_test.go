package loop

import (
	"strings"
	"testing"
)

// A repair that stops on a decision — the file the sensor asks for is gone,
// and it cannot be made up — is asked at a gate, as the implementation and
// the tests are, and runs again with the answer. Sensed again with nothing
// changed, its question was lost and the run paid for the same failure until
// its limit (0004, §2.5). Nobody to answer is an impasse, at once.
func TestABlockedRepairAsksAndResumes(t *testing.T) {
	broken := SensorResult{Failed: []string{"static"}, Findings: []SensorFinding{
		{Stage: "static", File: "backend/pedidos/service_test.go", Line: 10, Severity: "blocker", Message: "no required module provides package pedidostest"}}}

	w := newWorld(t)
	w.sensors.results = []SensorResult{broken, {}}
	w.agent.steps["repair"] = []step{block(w.root), nil}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s := w.run(t)
	if s.Outcome != "accepted" || path(t, w.root) != "implement sense repair repair-decide repair sense audit policy accepted" || w.gate.asked != 1 {
		t.Fatalf("outcome %s, path %s, asked %d", s.Outcome, path(t, w.root), w.gate.asked)
	}
	// The repair that runs again carries the answer, and the sensors ran
	// once for each repair that changed something: twice in all.
	if again := w.agent.turns[2]; again.Role != "gofi-repair" || !strings.Contains(again.Prompt, "Arredonda?") {
		t.Errorf("the resumed repair does not carry the decision:\n%s", again.Prompt)
	}
	if len(w.sensors.results) != 0 {
		t.Errorf("sensor runs left: %d", len(w.sensors.results))
	}

	w = newWorld(t)
	w.gate.answer = false
	w.sensors.results = []SensorResult{broken, broken, broken}
	w.agent.steps["repair"] = []step{block(w.root)}
	if s := w.run(t); s.Outcome != "impasse" || path(t, w.root) != "implement sense repair repair-decide impasse" || len(w.sensors.results) != 2 {
		t.Errorf("unanswered: outcome %s, path %s, sensor runs left %d", s.Outcome, path(t, w.root), len(w.sensors.results))
	}
}
