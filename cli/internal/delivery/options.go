package delivery

import (
	"fmt"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// How an audit runs — in lenses, or by the general lens alone — and that
// lens.
const (
	AuditLenses = "lenses"
	AuditSingle = "single"
	generalLens = "gofi-qa"
)

// lensWarm is how long the lenses of an audit wait for the first to be
// answered — some 3 s, measured — before they start anyway.
const lensWarm = 10 * time.Second

// landPoll is how often a waiting landing looks again.
const landPoll = 10 * time.Second

// loopPolicy is the project's convergence policy, from loop in .gofi.yaml:
// absent, the defaults — no budget, the flow's limits, clean, on_no_progress.
func loopPolicy(cfg *config.GofiConfig) loop.Policy {
	if cfg.Loop == nil {
		return loop.Policy{}
	}
	l := cfg.Loop
	return loop.Policy{MaxIterations: l.MaxIterations, BudgetUSD: l.BudgetUSD, Accept: l.Accept, Escalate: l.Escalate, AuditParallel: l.AuditParallel, TurnBudgetUSD: l.TurnBudgetUSD}
}

// runPolicy is the policy of one run: the project's, with its turns bounded
// and, for the share of a batch's budget left to it, its budget lowered.
func runPolicy(cfg *config.GofiConfig, budget float64) (loop.Policy, error) {
	p := loopPolicy(cfg)
	var err error
	if p.TurnTimeout, err = turnTimeout(cfg); err != nil {
		return p, err
	}
	if err := p.Check(); err != nil {
		return p, err
	}
	if budget > 0 && (p.BudgetUSD == 0 || budget < p.BudgetUSD) {
		p.BudgetUSD = budget
	}
	return p, nil
}

// auditOf is how a run is audited: as asked, else as loop.audit says; empty,
// in lenses.
func auditOf(cfg *config.GofiConfig, asked string) (string, error) {
	if asked == "" && cfg.Loop != nil {
		asked = cfg.Loop.Audit
	}
	if asked != "" && asked != AuditSingle && asked != AuditLenses {
		return "", fmt.Errorf("loop.audit: %q — %s or %s", asked, AuditLenses, AuditSingle)
	}
	return asked, nil
}

// defaultTurnTimeout bounds a turn when loop.turn_timeout does not say: above
// the 20 minutes a sensor stage may take, so a turn that verifies its work is
// not cut by the build it waits for.
const defaultTurnTimeout = 45 * time.Minute

// turnTimeout is loop.turn_timeout, else the default; 0 does not bound.
func turnTimeout(cfg *config.GofiConfig) (time.Duration, error) {
	if cfg.Loop == nil || cfg.Loop.TurnTimeout == "" {
		return defaultTurnTimeout, nil
	}
	d, err := time.ParseDuration(cfg.Loop.TurnTimeout)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("loop.turn_timeout %q: a Go duration (45m, 1h), or 0 for no limit", cfg.Loop.TurnTimeout)
	}
	return d, nil
}

// defaultGateTimeout is how long a run waits at its gate when neither the
// flag nor loop.gate_timeout says: long enough to answer from another
// terminal, short enough that a forgotten run ends in impasse, not forever.
const defaultGateTimeout = 30 * time.Minute

// gateTimeout is the wait of the gate: the flag, else loop.gate_timeout,
// else the default. 0 does not wait — a script nobody answers.
func gateTimeout(cfg *config.GofiConfig, flag string) (time.Duration, error) {
	v := flag
	if v == "" && cfg.Loop != nil {
		v = cfg.Loop.GateTimeout
	}
	if v == "" {
		return defaultGateTimeout, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("gate timeout %q: %s", v, i18n.T("run.gate_timeout_invalid"))
	}
	return d, nil
}
