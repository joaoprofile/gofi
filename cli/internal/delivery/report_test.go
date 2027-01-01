package delivery

import (
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/host"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// The report said what a run cost and how many turns, not where: a run
// twice as dear could not be told from another by more than the price. It
// adds up the tokens, the tool calls and the time, and says them by role.
func TestTheReportSaysWhatEachRoleSpent(t *testing.T) {
	agents := []loop.AgentState{
		{Role: "gofi-eng", CostUSD: 1.5, Seconds: 300, Usage: &loop.Usage{Input: 1000, CacheRead: 120000, Output: 8000, Tools: 40}},
		{Role: "gofi-qa", CostUSD: 0.4, Seconds: 90, Usage: &loop.Usage{Input: 500, CacheRead: 30000, Output: 2000, Tools: 12}},
		{Role: "gofi-eng", CostUSD: 0.6, Seconds: 60, Usage: &loop.Usage{Input: 200, CacheRead: 20000, Output: 1000, Tools: 9}},
	}
	got := deliveryReport(&loop.State{Change: "c", Context: "x", Run: "r-1", Outcome: "accepted", CostUSD: 2.5}, agents, nil, "")
	for _, want := range []string{
		"| Uso | 171.700 tokens de entrada (170.000 do cache) · 11.000 de saída · 61 chamadas de ferramenta · 7m30s de agentes |",
		"| gofi-eng | 2 | 49 | 141.200 | 9.000 | 2.10 | 6m0s |",
		"| gofi-qa | 1 | 12 | 30.500 | 2.000 | 0.40 | 1m30s |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "| gofi-eng |") > strings.Index(got, "| gofi-qa |") {
		t.Error("the dearest role must come first")
	}
}

// The report says the model of each turn and what each sensor stage cost,
// slowest first: a run is told from another by where its time went too
// (0004, O1).
func TestTheReportSaysTheModelOfEachTurnAndWhatTheSensorsCost(t *testing.T) {
	agents := []loop.AgentState{
		{ID: "implement-1", Role: "gofi-eng", Tier: host.Standard, Model: "claude-sonnet", CostUSD: 1.5, Seconds: 300},
		{ID: "repair-2", Role: "gofi-repair", Tier: host.Light, CostUSD: 0.1, Seconds: 20},
	}
	got := deliveryReport(&loop.State{Change: "c", Context: "x", Run: "r-1", Outcome: "accepted",
		Sensed: map[string]loop.StageTotal{"build": {Runs: 2, Cached: 1, Seconds: 8.25}, "test": {Runs: 2, Seconds: 95}}}, agents, nil, "")
	for _, want := range []string{
		"| implement-1 | gofi-eng | standard | claude-sonnet | 1.50 | 300 |",
		"| repair-2 | gofi-repair | light |  | 0.10 | 20 |",
		"## Tempo por sensor\n\n| Estágio | Rodou | Do cache | Tempo |\n|---|---|---|---|\n| test | 2 | 0 | 1m35s |\n| build | 2 | 1 | 8.3s |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report lacks %q:\n%s", want, got)
		}
	}
	// A run whose sensors said nothing of their time has no such table.
	if got := deliveryReport(&loop.State{Change: "c", Context: "x", Run: "r-1"}, agents, nil, ""); strings.Contains(got, "Tempo por sensor") {
		t.Errorf("a table with no stage:\n%s", got)
	}
}
