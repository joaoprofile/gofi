package delivery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/trace"
)

// ReportFile is where a run's delivery report is kept, in its folder;
// TraceFile its trace matrix.
const (
	ReportFile = "report.md"
	TraceFile  = "trace.json"
)

// Report is the delivery report of a run: the one it kept, or, for a run
// that did not get there, one assembled from its state.
func Report(root, run string) (string, error) {
	if data, err := os.ReadFile(filepath.Join(loop.Dir(root, run), ReportFile)); err == nil {
		return string(data), nil
	}
	s, err := loop.LoadState(root, run)
	if err != nil {
		return "", err
	}
	agents, _ := loop.Agents(root, s.Run)
	return deliveryReport(s, agents, nil, findingsSection(root, s)), nil
}

// findingsSection is every finding the run's audits made, once each, with how
// it ended. A run older than the record has none to show.
func findingsSection(root string, s *loop.State) string {
	all := loop.ReadFindings(root, s.Run)
	if len(all) == 0 {
		return ""
	}
	last := map[string]int{}
	for i, f := range all {
		last[f.Fingerprint] = i
	}
	var b strings.Builder
	b.WriteString("\n### Achados das auditorias\n\n")
	for i, f := range all {
		if last[f.Fingerprint] == i {
			fmt.Fprintf(&b, "- [%s] %s — %s (%s; iteração %d)\n", f.Severity, f.Rule, f.Message, loop.Situation(s, f), f.Iter)
		}
	}
	return b.String()
}

// writeReport keeps the delivery report of a run in its folder.
func writeReport(root string, s *loop.State, rows []trace.Row) (string, error) {
	agents, _ := loop.Agents(root, s.Run)
	// The matrix, as the panel draws it: what the report's table is made of.
	if rows != nil {
		if data, err := json.MarshalIndent(map[string]any{"schema": "gofi.trace/v1", "ref": s.Change, "rows": rows}, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(loop.Dir(root, s.Run), TraceFile), append(data, '\n'), 0o644)
		}
	}
	p := filepath.Join(loop.Dir(root, s.Run), ReportFile)
	return p, os.WriteFile(p, []byte(deliveryReport(s, agents, rows, findingsSection(root, s))), 0o644)
}

// lastAudit are the roles of the run's last audit.
func lastAudit(agents []loop.AgentState) []string {
	iter := 0
	for _, a := range agents {
		if a.Node == "audit" && a.Iter > iter {
			iter = a.Iter
		}
	}
	var out []string
	for _, a := range agents {
		if a.Node == "audit" && a.Iter == iter {
			out = append(out, a.Role)
		}
	}
	return out
}

// deliveryReport is what a run delivered, for the person who reviews it:
// nothing in it is a model's word — the state, the trace, the graph's
// diff, the agents' records.
func deliveryReport(s *loop.State, agents []loop.AgentState, rows []trace.Row, findings string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Entrega — %s (%s)\n\n", s.Change, s.Context)
	b.WriteString("| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Execução | `%s` |\n", s.Run)
	outcome := s.Outcome
	if s.Verdict != "" {
		outcome += " · veredicto " + s.Verdict
	}
	fmt.Fprintf(&b, "| Resultado | %s · %d voltas de retrabalho |\n", outcome, s.Rounds)
	fmt.Fprintf(&b, "| Custo | US$ %.2f · %d turnos |\n", s.CostUSD, len(agents))
	if u, secs := totalUsage(agents); u.Input+u.Output+u.Tools > 0 || secs > 0 {
		fmt.Fprintf(&b, "| Uso | %s tokens de entrada (%s do cache) · %s de saída · %d chamadas de ferramenta · %s de agentes |\n",
			thousands(u.Input+u.CacheRead+u.CacheWrite), thousands(u.CacheRead), thousands(u.Output), u.Tools, (time.Duration(secs) * time.Second).Round(time.Second))
	}
	switch {
	case s.Kept != "":
		fmt.Fprintf(&b, "| Trabalho guardado | branch `%s` |\n", s.Kept)
	case s.Branch != "":
		fmt.Fprintf(&b, "| Branch | `%s` → `%s` (%s) |\n", s.Branch, s.Base, s.Landing)
	case s.Base != "" && s.Landing == loop.LandingDone:
		fmt.Fprintf(&b, "| Commit | em `%s` |\n", s.Base)
	case s.Base != "" && s.Outcome == "accepted":
		fmt.Fprintf(&b, "| Commit | **não feito** — o trabalho está na árvore, sem commit em `%s` |\n", s.Base)
	}
	if s.Proposal != "" {
		fmt.Fprintf(&b, "| Proposta de emenda | `%s` |\n", s.Proposal)
	}

	b.WriteString("\n## Rastreio\n\n")
	if rows == nil {
		b.WriteString("Sem rastreio: a execução não chegou à entrega — `gofi trace " + s.Change + "`.\n")
	} else {
		b.WriteString("| Requisito / cenário | Implementa / testa |\n|---|---|\n")
		for _, r := range rows {
			name := r.ID + " — " + r.Title
			if r.Scenario {
				name = "  ↳ " + name
			}
			var at []string
			for _, m := range r.Marks {
				at = append(at, fmt.Sprintf("`%s:%d`", m.File, m.Line))
			}
			if len(at) == 0 {
				at = []string{"**lacuna**"}
			}
			fmt.Fprintf(&b, "| %s | %s |\n", name, strings.Join(at, ", "))
		}
	}

	if d := s.Diff; d != nil {
		b.WriteString("\n## O que mudou no código\n\n")
		for _, t := range d.Touched {
			where := t.File
			if t.Layer != "" {
				where += ", " + t.Layer
			}
			fmt.Fprintf(&b, "- `%s` (%s)\n", t.Symbol, where)
		}
		for _, r := range d.Removed {
			fmt.Fprintf(&b, "- removido: `%s`\n", r)
		}
		if d.Dependents > 0 {
			fmt.Fprintf(&b, "\n%d símbolos dependem do que mudou", d.Dependents)
			if len(d.Reach) > 0 {
				fmt.Fprintf(&b, ", nos contextos %s", strings.Join(d.Reach, ", "))
			}
			b.WriteString(".\n")
		}
	}

	if table := usageByRole(agents); table != "" {
		b.WriteString("\n## Uso por papel\n\n" + table)
	}
	if table := sensorTimes(s.Sensed); table != "" {
		b.WriteString("\n## Tempo por sensor\n\n" + table)
	}

	b.WriteString("\n## Auditoria\n\n")
	if lenses := lastAudit(agents); len(lenses) > 0 {
		fmt.Fprintf(&b, "Lentes da última auditoria: %s.\n", strings.Join(lenses, ", "))
	}
	fmt.Fprintf(&b, "Achados resolvidos ao longo da execução: %d.", len(s.Resolved))
	if len(s.Open) > 0 {
		b.WriteString(" Em aberto:\n\n")
		for _, f := range s.Open {
			fmt.Fprintf(&b, "- [%s] %s — %s\n", f.Severity, f.Rule, f.Message)
		}
	} else {
		b.WriteString(" Nenhum em aberto.\n")
	}
	b.WriteString(findings)

	if len(s.Notes) > 0 {
		b.WriteString("\n## Ressalvas do contrato\n\nA auditoria achou no contrato o que não impede esta entrega — o código cumpre o que ele diz — e cabe numa próxima mudança:\n\n")
		for _, f := range s.Notes {
			fmt.Fprintf(&b, "- [%s] %s — %s\n", f.Severity, f.Rule, f.Message)
		}
	}
	if len(agents) > 0 {
		b.WriteString("\n## Turnos\n\n| Agente | Papel | Tier | Modelo | US$ | s |\n|---|---|---|---|---|---|\n")
		for _, a := range agents {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %.2f | %.0f |\n", a.ID, a.Role, a.Tier, a.Model, a.CostUSD, a.Seconds)
		}
	}
	return b.String()
}

// totalUsage adds up what every agent of a run spent in tokens, tool calls
// and seconds.
func totalUsage(agents []loop.AgentState) (loop.Usage, float64) {
	var u loop.Usage
	secs := 0.0
	for _, a := range agents {
		secs += a.Seconds
		if a.Usage != nil {
			u.Input += a.Usage.Input
			u.Output += a.Usage.Output
			u.CacheRead += a.Usage.CacheRead
			u.CacheWrite += a.Usage.CacheWrite
			u.Tools += a.Usage.Tools
		}
	}
	return u, secs
}

// usageByRole is the report's table of what each role spent, dearest first:
// where a run's cost went.
func usageByRole(agents []loop.AgentState) string {
	type row struct {
		role         string
		turns, tools int
		in, out      int
		usd, secs    float64
	}
	by := map[string]*row{}
	for _, a := range agents {
		r := by[a.Role]
		if r == nil {
			r = &row{role: a.Role}
			by[a.Role] = r
		}
		r.turns++
		r.usd += a.CostUSD
		r.secs += a.Seconds
		if a.Usage != nil {
			r.tools += a.Usage.Tools
			r.in += a.Usage.Input + a.Usage.CacheRead + a.Usage.CacheWrite
			r.out += a.Usage.Output
		}
	}
	if len(by) == 0 {
		return ""
	}
	rows := make([]*row, 0, len(by))
	for _, r := range by {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].usd != rows[j].usd {
			return rows[i].usd > rows[j].usd
		}
		return rows[i].role < rows[j].role
	})
	var b strings.Builder
	b.WriteString("| Papel | Turnos | Ferramentas | Tokens de entrada | Tokens de saída | US$ | Tempo |\n|---|---|---|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %s | %.2f | %s |\n", r.role, r.turns, r.tools, thousands(r.in), thousands(r.out), r.usd, (time.Duration(r.secs) * time.Second).Round(time.Second))
	}
	return b.String()
}

// sensorTimes is the report's table of what each sensor stage cost the run,
// slowest first: where its time went besides the agents (0004, O1).
func sensorTimes(sensed map[string]loop.StageTotal) string {
	if len(sensed) == 0 {
		return ""
	}
	stages := make([]string, 0, len(sensed))
	for stage := range sensed {
		stages = append(stages, stage)
	}
	sort.Slice(stages, func(i, j int) bool {
		if a, b := sensed[stages[i]].Seconds, sensed[stages[j]].Seconds; a != b {
			return a > b
		}
		return stages[i] < stages[j]
	})
	var b strings.Builder
	b.WriteString("| Estágio | Rodou | Do cache | Tempo |\n|---|---|---|---|\n")
	for _, stage := range stages {
		t := sensed[stage]
		fmt.Fprintf(&b, "| %s | %d | %d | %s |\n", stage, t.Runs, t.Cached, (time.Duration(t.Seconds * float64(time.Second))).Round(100*time.Millisecond))
	}
	return b.String()
}

// thousands writes a count with a dot between each group of three digits.
func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}
