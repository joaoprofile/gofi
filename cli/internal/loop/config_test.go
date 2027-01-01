package loop

import (
	"slices"
	"sort"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
)

// The config refuses a loop block by lists of its own — it cannot read the
// loop's —, so they are held here to what the loop runs: a stage or a policy
// added to one and not to the other fails this test, not a project.
func TestTheConfigNamesWhatTheLoopRuns(t *testing.T) {
	var own []string
	for s := range stages {
		own = append(own, s)
	}
	sort.Strings(own)
	named := slices.Clone(config.LoopSensorStages)
	sort.Strings(named)
	if !slices.Equal(own, named) {
		t.Errorf("sensor stages: the loop runs %v, the config takes %v", own, named)
	}
	for _, accept := range config.LoopAccepts {
		if err := (Policy{Accept: accept}).Check(); err != nil {
			t.Errorf("loop.accept %q: %v", accept, err)
		}
	}
	if !slices.Equal(config.LoopAccepts, []string{AcceptClean, AcceptCaveats}) {
		t.Errorf("loop.accept: the config takes %v", config.LoopAccepts)
	}
	for _, escalate := range config.LoopEscalations {
		if err := (Policy{Escalate: escalate}).Check(); err != nil {
			t.Errorf("loop.escalate %q: %v", escalate, err)
		}
	}
	if !slices.Equal(config.LoopEscalations, []string{EscalateOnNoProgress, EscalateOnFirstReject, EscalateNever}) {
		t.Errorf("loop.escalate: the config takes %v", config.LoopEscalations)
	}
}
