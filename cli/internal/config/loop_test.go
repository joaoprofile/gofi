package config

import (
	"strings"
	"testing"
)

// The loop block is checked when the config is read: a word the loop does
// not know is said, with the key and what it takes — never read as the
// default in silence.
func TestALoopBlockTheLoopWouldNotRunIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		loop Loop
		want string
	}{
		"plan":          {Loop{Plan: "layer"}, `loop.plan: "layer" invalid (expected layers)`},
		"audit":         {Loop{Audit: "lens"}, `loop.audit: "lens" invalid (expected lenses|single)`},
		"accept":        {Loop{Accept: "caveats"}, "loop.accept"},
		"escalate":      {Loop{Escalate: "always"}, "loop.escalate"},
		"gate timeout":  {Loop{GateTimeout: "30"}, `loop.gate_timeout: "30" is not a duration`},
		"turn timeout":  {Loop{TurnTimeout: "-5m"}, "loop.turn_timeout"},
		"iterations":    {Loop{MaxIterations: -1}, "loop.max_iterations"},
		"budget":        {Loop{BudgetUSD: -2}, "loop.budget_usd"},
		"turn budget":   {Loop{TurnBudgetUSD: -0.5}, "loop.turn_budget_usd"},
		"run budget":    {Loop{RunBudgetUSD: -1}, "loop.run_budget_usd"},
		"lenses":        {Loop{AuditParallel: -1}, "loop.audit_parallel"},
		"agents":        {Loop{MaxAgents: -1}, "loop.max_agents"},
		"implement":     {Loop{Implement: "both"}, "loop.implement"},
		"unknown stage": {Loop{Sensors: map[string]Sensor{"lint": {Run: "make lint"}}}, `loop.sensors: "lint" is not a stage`},
	} {
		c := validConfig()
		c.Loop = &tc.loop
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

// What the loop takes passes: every word it knows, a duration of zero, a
// stage turned off by an empty command — and no block at all.
func TestALoopBlockTheLoopRunsIsAccepted(t *testing.T) {
	blocks := []*Loop{
		nil,
		{},
		DefaultLoop(),
		{Plan: "layers", Audit: "single", Accept: "ressalvas", Escalate: "never", GateTimeout: "0", TurnTimeout: "1h30m",
			MaxIterations: 3, BudgetUSD: 5, TurnBudgetUSD: 1.5, RunBudgetUSD: 20, AuditParallel: 2, MaxAgents: 4,
			Sensors: map[string]Sensor{"security": {Run: "horusec start", Format: "sarif", Report: "out.sarif"}, "static": {}}},
	}
	for _, audit := range LoopAudits {
		blocks = append(blocks, &Loop{Audit: audit})
	}
	for _, accept := range LoopAccepts {
		blocks = append(blocks, &Loop{Accept: accept})
	}
	for _, escalate := range LoopEscalations {
		blocks = append(blocks, &Loop{Escalate: escalate})
	}
	for _, stage := range LoopSensorStages {
		blocks = append(blocks, &Loop{Sensors: map[string]Sensor{stage: {Run: "true"}}})
	}
	for i, l := range blocks {
		c := validConfig()
		c.Loop = l
		if err := c.Validate(); err != nil {
			t.Errorf("block %d (%+v): %v", i, l, err)
		}
	}
}

// A UI surface has its own command of a stage, <stage>:<surface>: of the
// stages a surface has commands for, and of a surface the project declares.
func TestASurfacesSensorIsOfAStageAndASurfaceTheProjectHas(t *testing.T) {
	with := func(key string) *GofiConfig {
		c := validConfig()
		c.Frontend = &UISurface{Framework: FrameworkReact, Path: "web"}
		c.Loop = &Loop{Sensors: map[string]Sensor{key: {Run: "cd {src} && npm test"}}}
		return c
	}
	for _, key := range []string{"build:frontend", "static:frontend", "test:frontend"} {
		if err := with(key).Validate(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	for key, want := range map[string]string{
		"test:admin":     `"admin" is not a UI surface of this project (frontend)`,
		"trace:frontend": "only build, static, test have a command by surface",
		"lint:frontend":  `"lint" is not a stage`,
		"test:":          `"" is not a UI surface`,
	} {
		if err := with(key).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", key, err, want)
		}
	}
	if stage, surface := SurfaceStage("test:frontend"); stage != "test" || surface != "frontend" {
		t.Errorf("SurfaceStage = %q, %q", stage, surface)
	}
	if stage, surface := SurfaceStage("test"); stage != "test" || surface != "" {
		t.Errorf("SurfaceStage of a stage alone = %q, %q", stage, surface)
	}
}
