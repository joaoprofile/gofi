package loop

import (
	"testing"
)

// What a run cost besides its agents is on its state — each sensor stage,
// the times it ran, the times the cache spared it, the seconds it took — and
// each agent's record names the model that answered: what a run is compared
// to another by (0004, O1).
func TestARunKeepsWhatItsSensorsCostAndTheModelOfEachTurn(t *testing.T) {
	w := newWorld(t)
	w.agent.model = "claude-sonnet"
	w.sensors.results = []SensorResult{
		{Failed: []string{"build"},
			Findings: []SensorFinding{{Stage: "build", File: "backend/pedidos/service.go", Line: 12, Severity: "blocker", Message: "undefined: Total"}},
			Timings:  []StageTime{{Stage: "integrity", Seconds: 0.5}, {Stage: "build", Seconds: 2}}},
		{Timings: []StageTime{{Stage: "integrity", Seconds: 0.5}, {Stage: "build", Cached: true}, {Stage: "test", Seconds: 5}}},
	}
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	s := w.run(t)
	if s.Outcome != "accepted" {
		t.Fatalf("outcome %s, path %s", s.Outcome, path(t, w.root))
	}
	want := map[string]StageTotal{
		"integrity": {Runs: 2, Seconds: 1},
		"build":     {Runs: 1, Cached: 1, Seconds: 2},
		"test":      {Runs: 1, Seconds: 5},
	}
	if len(s.Sensed) != len(want) {
		t.Fatalf("sensed %+v", s.Sensed)
	}
	for stage, total := range want {
		if s.Sensed[stage] != total {
			t.Errorf("%s: %+v, want %+v", stage, s.Sensed[stage], total)
		}
	}
	// It is kept across a resume: it is the state's, not the process's.
	loaded, err := LoadState(w.root, "r-1")
	if err != nil || loaded.Sensed["build"] != want["build"] {
		t.Errorf("state on disk: %+v, %v", loaded, err)
	}
	agents, err := Agents(w.root, "r-1")
	if err != nil || len(agents) != 3 {
		t.Fatalf("agents %+v, %v", agents, err)
	}
	for _, a := range agents {
		if a.Model != "claude-sonnet" {
			t.Errorf("%s (%s): model %q", a.ID, a.Role, a.Model)
		}
	}
}
