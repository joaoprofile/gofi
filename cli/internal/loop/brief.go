package loop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/intake"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// rerunnable are the stages an auditor would run again only to see them pass.
var rerunnable = []string{"build", "static", "test"}

// sensorsPassed tells an auditor what the sensors already said of the tree it
// reads: the audit is only reached when they pass, and its turn changes no
// file, so running them again says the same and costs a step.
func sensorsPassed(s *State) string {
	if s.Sensor == nil || len(s.Sensor.Failed) > 0 {
		return ""
	}
	var passed []string
	for _, st := range rerunnable {
		if slices.Contains(s.Sensor.Stages, st) {
			passed = append(passed, st)
		}
	}
	if len(passed) == 0 {
		return ""
	}
	return fmt.Sprintf("Os sensores %s passaram há pouco, nesta mesma árvore: não rode `verify` para confirmar de novo. Use-o só para ler um resultado que o seu papel audita — o rastreio (`trace`) de requisito sem código e de cenário sem teste. Sensor verde não é veredicto: o seu vem do código do escopo, lido contra o que o seu papel confere.\n", strings.Join(passed, ", "))
}

// DefaultBrief is the turn an agent node sends: the role's skill, invoked on
// the change, with what the run knows that the role needs now — the sensor
// output that failed, the findings still open — and where to write a
// decision it cannot find. Assembled from the state, never from what a model
// said before: each turn runs in a fresh session and reads the rest on disk.
func DefaultBrief(rl role.Role, s *State, elicitFile string) string {
	var b strings.Builder
	// A skill is invoked by its slash command, first; an internal role is
	// named last, so the lenses of one audit open on the same words — the
	// cached prefix they share.
	if !rl.Contract.Internal() {
		fmt.Fprintf(&b, "/%s ", rl.Name)
	}
	// The first paragraph is the same words for every turn of the run, and the
	// change goes after it (withChange): the iteration comes in the second, or
	// every turn after the first would write the change to the cache again
	// instead of reading it.
	if dir := s.ChangeDir; dir != "" {
		fmt.Fprintf(&b, "Trabalhe na mudança aprovada `%s` do contexto %s — a proposta, os deltas e o design em `%s/`.\n\n",
			s.Change, s.Context, dir)
	} else {
		fmt.Fprintf(&b, "Trabalhe na mudança aprovada `%s` do contexto %s — `gofi change list` diz a pasta dela.\n\n",
			s.Change, s.Context)
	}
	fmt.Fprintf(&b, "Iteração %d da execução %s.\n\n", s.Iter, s.Run)
	// What failed and what is open is for the roles that change the code:
	// the others — an audit, the delivery, the lesson — have nothing to fix;
	// the triage, what is open.
	fixes := slices.Contains(fixingStages, rl.Contract.Stage)
	if fixes && s.Sensor != nil && len(s.Sensor.Failed) > 0 {
		failed, findings := refused(rl, s.Sensor)
		fmt.Fprintf(&b, "**Os sensores falharam em %s.** Corrija antes de qualquer outra coisa:\n\n", strings.Join(failed, ", "))
		if len(findings) > 0 {
			b.WriteString(FormatFindings(findings))
		} else {
			fmt.Fprintf(&b, "```\n%s\n```\n\n", clip(s.Sensor.Output, 4000))
		}
	}
	// The triage reads what is open too: it is what its proposal is about.
	if (fixes || rl.Contract.Stage == "triage") && len(s.Open) > 0 {
		b.WriteString("**Achados abertos da auditoria** — corrija todos, sem ampliar o escopo:\n\n")
		for _, f := range s.Open {
			fmt.Fprintf(&b, "- [%s] %s — %s (`%s`)\n", f.Severity, f.Rule, f.Message, f.Fingerprint)
		}
		b.WriteString("\n")
	}
	// A turn that goes back to work is a fresh session: without the map of
	// what the run already wrote, it spends its first calls finding it again.
	rework := s.Sensor != nil && len(s.Sensor.Failed) > 0 || len(s.Open) > 0
	if fixes && rework && s.Diff != nil && len(s.Diff.Touched) > 0 {
		b.WriteString(scope(s.Diff, "**O que a execução já escreveu**, pelo grafo de código — parta daqui, sem redescobrir o código:"))
	}
	switch {
	case rl.Contract.Stage == "plan":
		fmt.Fprintf(&b, "Grave o plano em `%s`, exatamente neste formato — tarefas na ordem em que são feitas, `layer` uma de %s, `files` os caminhos (ou pastas terminadas em `/`) que cada tarefa escreve, a partir da raiz do projeto:\n\n```json\n%s\n```\n\n", planFile(s.Run), strings.Join(role.Layers, ", "), PlanExample)
	case len(tasksOf(s, rl)) > 0:
		// The screens' tests are still their role's: gofi-test is
		// dispatched for a backend.
		tests := ", e os testes do `gofi-test`"
		if rl.Contract.Layer == role.LayerUI {
			tests = ""
		}
		fmt.Fprintf(&b, "**Suas tarefas** — camada %s do plano; as outras camadas são de outros papéis%s:\n\n", rl.Contract.Layer, tests)
		for _, t := range tasksOf(s, rl) {
			fmt.Fprintf(&b, "- %s — %s (%s) → %s\n", t.ID, t.Summary, strings.Join(t.Reqs, ", "), strings.Join(t.Files, ", "))
		}
		b.WriteString("\n")
	case rl.Contract.Stage == "deliver":
		fmt.Fprintf(&b, "A mudança foi aceita. Grave a mensagem do commit dela em `%s` — a primeira linha `<tipo>(%s): <o que a mudança faz>`, com até 72 caracteres, uma linha em branco, e o corpo: por que a mudança existe (a proposta) e o que mudou no código (o escopo abaixo), em frases curtas. Sem nome de agente, ferramenta ou modelo. É a única escrita deste turno.\n\n", CommitFile(s.Run), s.Context)
		if s.Diff != nil && len(s.Diff.Touched) > 0 {
			b.WriteString(scope(s.Diff, "**O que mudou**, pelo grafo de código:"))
		}
	case rl.Contract.Stage == "learn":
		b.WriteString(learnBrief(s))
	case rl.Contract.Stage == "test":
		b.WriteString("Escreva os testes **a partir dos cenários dos deltas**, não do código: o código é a coisa testada. Do código, leia só as assinaturas públicas que o teste chama (`gofi show <símbolo>`).\n\n")
	}
	if rl.Contract.Stage == "audit" && s.Diff != nil && len(s.Diff.Touched)+len(s.Diff.Removed) > 0 {
		b.WriteString(scope(s.Diff, "**Escopo da auditoria** — o grafo de código diz o que a mudança tocou desde o início da execução. Audite isto e o que depende disto; o resto do código não é desta mudança:"))
	}
	// Triage is where a run that cannot go on says why, for the person.
	if rl.Contract.Stage == "triage" && s.Proposal != "" {
		why := "a auditoria achou defeito do contrato (dono spec ou pd)"
		if s.Stuck {
			why = "o trabalho não progride nem no tier mais alto"
		}
		if len(s.Ambiguous) > 0 {
			why += fmt.Sprintf("; as lentes divergiram sobre o dono de %s", strings.Join(s.Ambiguous, ", "))
		}
		fmt.Fprintf(&b, "**A execução não pode seguir:** %s. Grave a proposta de emenda em `%s` — é a única escrita deste turno — e encerre: a execução para em impasse e a pessoa decide pela sua proposta.\n\n", why, s.Proposal)
	}
	// The delivery and the lesson write one file each and decide nothing.
	if rl.Contract.Stage != "deliver" && rl.Contract.Stage != "learn" {
		fmt.Fprintf(&b, "Faltou uma decisão que a mudança não cobre? Não suponha nem pergunte na conversa: grave a pergunta em `%s`, exatamente neste formato, e encerre o turno:\n\n```json\n%s\n```\n\n", elicitFile, intake.ElicitExample)
	}
	// A role with a grant has no shell: it is told what to use instead, so a
	// turn is not spent on commands that are refused.
	if len(rl.Contract.Tools) > 0 && !slices.Contains(rl.Contract.Tools, "shell") {
		fmt.Fprintf(&b, "Você não tem shell neste turno. Para compilar, analisar e testar use a ferramenta `verify` do gofi — com run %s e change %s ela confere também o grafo e a rastreabilidade —; para achar e entender código e documentos, `find`, `show` e `path` — texto exato (uma string, uma chave de config, um SQL) é `find` com `text` ou `regex`, que devolve cada linha sob o símbolo que a contém; `Grep` e `Glob` não existem neste turno —; para saber o que depende de um símbolo ou arquivo, `impact`. O índice, o loop atualiza depois do seu turno.\n\n", s.Run, s.Change)
	}
	switch {
	case slices.Contains(s.Lenses, rl.Name):
		// One lens of several: its verdict is a part, merged by gofi.
		fmt.Fprintf(&b, "Você é uma das lentes desta auditoria (%s): audite só o que o seu papel cobre — as outras lentes cobrem o resto. Grave o veredicto com a ferramenta `verdict_write` do gofi (context %s, run %s, iter %d, lens %s) — o mesmo que `gofi verdict write %s --run %s --iter %d --lens %s`. Não grave a memória do contexto: o gofi junta as lentes.\n", strings.Join(s.Lenses, ", "), s.Context, s.Run, s.Iter, rl.Name, s.Context, s.Run, s.Iter, rl.Name)
	case rl.Contract.Stage == "audit":
		fmt.Fprintf(&b, "Grave o veredicto com a ferramenta `verdict_write` do gofi (context %s, run %s, iter %d) — o mesmo que `gofi verdict write %s --run %s --iter %d`.\n", s.Context, s.Run, s.Iter, s.Context, s.Run, s.Iter)
	}
	if rl.Contract.Stage == "audit" {
		b.WriteString(sensorsPassed(s))
	}
	// An internal role's skill is not named here: withChange carries it
	// inline, after the change, where it is the same words on every turn of
	// the role.
	return b.String()
}

// fixingStages are the roles that change the code, and so are told what
// failed and what the audit left open.
var fixingStages = []string{"implement", "test", "repair"}

// repairStages are the stages whose findings the repair fixes alone.
var repairStages = []string{"build", "static", "graph"}

// refused is what of a failing sensor run a role has to fix. One round
// brings what every stage refused: a scenario with no test is not told to
// who may not write it, nor a failing test to the repair. A role with
// nothing of its own in it is told everything.
func refused(rl role.Role, res *SensorResult) ([]string, []SensorFinding) {
	mine := func(f SensorFinding) bool {
		gap := TraceGap(f) == traceTests
		switch rl.Contract.Stage {
		case "repair":
			return slices.Contains(repairStages, f.Stage)
		case "test":
			return gap
		}
		// The screens' tests are their own role's.
		return !gap || rl.Contract.Layer == role.LayerUI
	}
	var findings []SensorFinding
	var failed []string
	for _, f := range res.Findings {
		if mine(f) {
			findings = append(findings, f)
			if !slices.Contains(failed, f.Stage) {
				failed = append(failed, f.Stage)
			}
		}
	}
	if len(findings) == 0 {
		return res.Failed, res.Findings
	}
	return failed, findings
}

// maxFinding is how much of a sensor finding a turn reads: what broke and
// where, not the tool's whole page about it.
const maxFinding = 300

// FormatFindings lists the sensors' findings by file, each said once and
// short: what a turn reads of them, in the brief and from verify.
func FormatFindings(fs []SensorFinding) string {
	var b strings.Builder
	seen := map[string]bool{}
	var files []string
	byFile := map[string][]string{}
	for _, f := range fs {
		file := f.File
		if file == "" {
			file = f.Rule
		}
		at := ""
		if f.Line > 0 {
			at = fmt.Sprintf(":%d", f.Line)
		}
		if f.Symbol != "" {
			at += " · " + f.Symbol
		}
		msg := strings.TrimSpace(f.Message)
		if len(msg) > maxFinding {
			msg = msg[:maxFinding] + "…"
		}
		line := fmt.Sprintf("%s %s", at, msg)
		if f.Rule != "" && f.Rule != file {
			line += " [" + f.Rule + "]"
		}
		if seen[file+line] {
			continue
		}
		seen[file+line] = true
		if _, ok := byFile[file]; !ok {
			files = append(files, file)
		}
		byFile[file] = append(byFile[file], strings.TrimSpace(line))
	}
	for _, file := range files {
		fmt.Fprintf(&b, "- `%s`\n", file)
		for _, l := range byFile[file] {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
	}
	b.WriteString("\n")
	return b.String()
}

// maxScope is how many touched symbols the audit is named: past it, the
// files say the rest.
const maxScope = 40

// scope is what the graph says the change touched and what depends on it:
// the audit's scope, so it reads the change, not the project (0002, D11),
// and what the delivery says changed.
func scope(d *GraphDiff, intro string) string {
	var b strings.Builder
	b.WriteString(intro + "\n\n")
	for i, t := range d.Touched {
		if i == maxScope {
			fmt.Fprintf(&b, "- … +%d símbolos\n", len(d.Touched)-maxScope)
			break
		}
		where := t.File
		if t.Layer != "" {
			where += ", " + t.Layer
		}
		fmt.Fprintf(&b, "- `%s` (%s)\n", t.Symbol, where)
	}
	if len(d.Removed) > 0 {
		fmt.Fprintf(&b, "- removidos: %s\n", strings.Join(d.Removed, ", "))
	}
	switch {
	case d.Dependents == 0:
		b.WriteString("\nNenhum outro símbolo do projeto depende do que mudou.\n\n")
	case len(d.Reach) > 0:
		fmt.Fprintf(&b, "\n%d símbolos dependem disto, nos contextos %s — `impact` os lista; confira que a mudança não os quebra.\n\n", d.Dependents, strings.Join(d.Reach, ", "))
	default:
		fmt.Fprintf(&b, "\n%d símbolos dependem disto — `impact` os lista; confira que a mudança não os quebra.\n\n", d.Dependents)
	}
	return b.String()
}

// clip keeps the end of a long output, where a build or a test says what broke.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "…\n" + s[len(s)-max:]
}
