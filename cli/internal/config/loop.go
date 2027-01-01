package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// What the loop block takes. The loop decides by these words; a value it does
// not know used to be read as the default, in silence (0004, Fase 0). The
// loop's own tests hold these lists to what it runs.
var (
	// LoopPlans: how a backend change is implemented, besides one role.
	LoopPlans = []string{"layers"}
	// LoopImplements: whether the backend and the screens of one change are
	// written at once.
	LoopImplements = []string{"parallel", LoopImplementSerial}
	// LoopAudits: how the audit runs.
	LoopAudits = []string{"lenses", "single"}
	// LoopAccepts: the verdict a change is accepted on.
	LoopAccepts = []string{"clean", "ressalvas"}
	// LoopEscalations: when a role that does not progress runs one tier up.
	LoopEscalations = []string{"on_no_progress", "on_first_reject", "never"}
	// LoopSensorStages: the stages a sensor node can run.
	LoopSensorStages = []string{"integrity", "build", "static", "test", "graph", "trace", "security", "coverage"}
	// LoopSurfaceStages: the stages each UI surface has a command of its
	// own for, named in loop.sensors as <stage>:<surface> — test:frontend.
	LoopSurfaceStages = []string{"build", "static", "test"}
)

// LoopImplementSerial has one role implement after another.
const LoopImplementSerial = "serial"

// SurfaceStage splits a key of loop.sensors into its stage and the UI
// surface it is the command of; the surface is empty for a stage alone.
func SurfaceStage(key string) (stage, surface string) {
	stage, surface, _ = strings.Cut(key, ":")
	return stage, surface
}

// validate reports a loop block the loop would not run as written: a word it
// does not know, a duration it cannot read, a negative amount, a sensor for a
// stage no flow runs or a surface the project does not have. A stage with an
// empty command stays: it is how a project turns off the one its pack gives.
func (l *Loop) validate(surfaces []string) error {
	if l == nil {
		return nil
	}
	for _, f := range []struct {
		key, value string
		of         []string
	}{
		{"plan", l.Plan, LoopPlans},
		{"implement", l.Implement, LoopImplements},
		{"audit", l.Audit, LoopAudits},
		{"accept", l.Accept, LoopAccepts},
		{"escalate", l.Escalate, LoopEscalations},
	} {
		if f.value != "" && !slices.Contains(f.of, f.value) {
			return fmt.Errorf("loop.%s: %q invalid (expected %s)", f.key, f.value, strings.Join(f.of, "|"))
		}
	}
	for _, f := range []struct{ key, value string }{
		{"gate_timeout", l.GateTimeout},
		{"turn_timeout", l.TurnTimeout},
	} {
		if f.value == "" {
			continue
		}
		if d, err := time.ParseDuration(f.value); err != nil || d < 0 {
			return fmt.Errorf("loop.%s: %q is not a duration (e.g. 30m, 1h30m, or 0)", f.key, f.value)
		}
	}
	for _, f := range []struct {
		key   string
		value float64
	}{
		{"max_iterations", float64(l.MaxIterations)},
		{"budget_usd", l.BudgetUSD},
		{"turn_budget_usd", l.TurnBudgetUSD},
		{"run_budget_usd", l.RunBudgetUSD},
		{"audit_parallel", float64(l.AuditParallel)},
		{"max_agents", float64(l.MaxAgents)},
	} {
		if f.value < 0 {
			return fmt.Errorf("loop.%s: %v is negative (0 means no limit)", f.key, f.value)
		}
	}
	stages := make([]string, 0, len(l.Sensors))
	for stage := range l.Sensors {
		stages = append(stages, stage)
	}
	sort.Strings(stages)
	for _, key := range stages {
		stage, surface := SurfaceStage(key)
		if !slices.Contains(LoopSensorStages, stage) {
			return fmt.Errorf("loop.sensors: %q is not a stage (expected %s)", stage, strings.Join(LoopSensorStages, "|"))
		}
		if !strings.Contains(key, ":") {
			continue
		}
		if !slices.Contains(LoopSurfaceStages, stage) {
			return fmt.Errorf("loop.sensors: %q — only %s have a command by surface", key, strings.Join(LoopSurfaceStages, ", "))
		}
		if !slices.Contains(surfaces, surface) {
			return fmt.Errorf("loop.sensors: %q — %q is not a UI surface of this project (%s)", key, surface, strings.Join(surfaces, ", "))
		}
	}
	return nil
}
