package loop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// A turn of the loop gets a role's skill without what it says for a session
// a person conducts: the brief says what to read, and the skill said another
// thing (0004, O2). A heading inside a template's code fence is not a section.
func TestATurnGetsTheRolesCore(t *testing.T) {
	skill := "# papel\n\n## Leis\n\n1. Uma lei.\n\n## Fora do loop\n\nLeia o `.gofi.yaml` e o `AGENTS.md`.\n\n```markdown\n## Dentro da cerca\n```\n\n## Workflow\n\n1. Um passo.\n\n```markdown\n## Fora do loop\nmodelo\n```\n"
	got := roleCore(skill)
	for _, want := range []string{"# papel", "## Leis", "Uma lei.", "## Workflow", "Um passo.", "modelo"} {
		if !strings.Contains(got, want) {
			t.Errorf("the core lacks %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"Leia o `.gofi.yaml`", "Dentro da cerca"} {
		if strings.Contains(got, gone) {
			t.Errorf("the core carries %q:\n%s", gone, got)
		}
	}
	whole := "# papel\n\n## Leis\n\n1. Uma lei.\n\n## Workflow\n\n1. Um passo."
	if roleCore(whole) != whole {
		t.Errorf("a skill with no session section changed:\n%s", roleCore(whole))
	}
}

// The prompt of a turn carries the core of the installed skill, and the
// summaries of the SDK the role starts from, after it.
func TestThePromptCarriesTheCoreAndWhereToStart(t *testing.T) {
	work := t.TempDir()
	writeChange(t, work, "## Abordagem\n\nUm componente.\n")
	rl := role.Role{Name: "gofi-eng", Contract: role.Contract{Visibility: role.VisibilityInternal, Stage: "implement", Layer: "domain"}}
	p := filepath.Join(work, filepath.FromSlash(layout.RoleSkill(rl.Name, true)))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("---\nname: gofi-eng\n---\n# gofi-eng\n\n## Leis\n\n1. Uma lei.\n\n## Fora do loop\n\nLeia o AGENTS.md inteiro.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &State{Run: "r-1", Change: "alinhar", Context: "pricing", ChangeDir: "specs/pricing/changes/alinhar", Iter: 1}
	got := withChange(DefaultBrief(rl, s, "e.json"), work, s, rl, []string{".claude/sdk/go/knowledge/layer-service.md"})
	if !strings.Contains(got, "Uma lei.") || strings.Contains(got, "Leia o AGENTS.md inteiro.") {
		t.Errorf("the prompt does not carry the core alone:\n%s", got)
	}
	core, start, turn := strings.Index(got, "Uma lei."), strings.Index(got, "`.claude/sdk/go/knowledge/layer-service.md`"), strings.Index(got, "Iteração 1")
	if start < core || turn < start {
		t.Errorf("where to start must follow the role and come before what changes by turn (%d, %d, %d):\n%s", core, start, turn, got)
	}
}

// A role that implements starts from the summaries of its layer when the
// plan gives it tasks, and from every layer's when it implements them all;
// the screen and the other stages have none.
func TestTheSummariesARoleStartsFrom(t *testing.T) {
	r := &Runner{Guides: map[string][]string{"data": {"layer-repository.md", "layer-model.md"}, "domain": {"layer-service.md"}, "api": {"layer-handler.md"}}}
	impl := func(layer string) role.Role {
		return role.Role{Contract: role.Contract{Stage: "implement", Layer: layer}}
	}
	planned := &State{Plan: &Plan{Tasks: []Task{{ID: "T1", Layer: "data"}}}}
	if got := r.guides(impl("data"), planned); !slices.Equal(got, []string{"layer-repository.md", "layer-model.md"}) {
		t.Errorf("a planned layer starts from %v", got)
	}
	if got := r.guides(impl("domain"), &State{}); !slices.Equal(got, []string{"layer-repository.md", "layer-model.md", "layer-service.md", "layer-handler.md"}) {
		t.Errorf("one role for every layer starts from %v", got)
	}
	if got := r.guides(impl(role.LayerUI), &State{}); got != nil {
		t.Errorf("the screen starts from %v", got)
	}
	if got := r.guides(impl(""), &State{}); got != nil {
		t.Errorf("a role with no layer starts from %v", got)
	}
	if got := r.guides(role.Role{Contract: role.Contract{Stage: "audit"}}, planned); got != nil {
		t.Errorf("an audit starts from %v", got)
	}
	if guideText(nil) != "" {
		t.Error("no summary is still named")
	}
}

// The proposal and the deltas had no bound: past what a session is started
// with, the change left the prefix the turns of a run share. A delta that
// does not fit is cut between requirements, and the ones left out are named.
func TestADeltaPastTheBoundIsCutBetweenRequirements(t *testing.T) {
	work := t.TempDir()
	writeChange(t, work, "## Abordagem\n\nUm componente.\n")
	var delta strings.Builder
	delta.WriteString("---\ntipo: delta\n---\n## ADICIONADO\n\n")
	for i := 1; i <= 30; i++ {
		delta.WriteString("### Requisito: REQ-" + strings.Repeat("0", 2-len(itoa(i))) + itoa(i) + " — Regra\n\n" + strings.Repeat("O sistema DEVE. ", 250) + "\n\n")
	}
	p := filepath.Join(work, "specs/pricing/changes/alinhar/deltas/pricing.md")
	if err := os.WriteFile(p, []byte(delta.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got := changeText(work, "specs/pricing/changes/alinhar", false)
	if len(got) > MaxContract+4000 {
		t.Errorf("the change is %d bytes, past the bound of %d", len(got), MaxContract)
	}
	if !strings.Contains(got, "### Requisito: REQ-01 — Regra") || strings.Contains(got, "### Requisito: REQ-30 — Regra") {
		t.Error("the delta was not cut in order")
	}
	if !strings.Contains(got, "não couberam aqui:") || !strings.Contains(got, "Requisito: REQ-30 — Regra") {
		t.Errorf("the requirements left out are not named:\n%s", got[len(got)-1500:])
	}
	// Whole requirements only: the last one carried ends as it was written.
	carried := got[:strings.Index(got, "</documento>\n\nDe `")]
	if !strings.HasSuffix(strings.TrimSpace(carried), "O sistema DEVE.") {
		t.Errorf("a requirement was cut in the middle: …%q", carried[len(carried)-80:])
	}
	// A change within the bound is carried as it always was.
	small := t.TempDir()
	writeChange(t, small, "## Abordagem\n\nUm componente.\n")
	if strings.Contains(changeText(small, "specs/pricing/changes/alinhar", false), "não couberam") {
		t.Error("a change within the bound was cut")
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

const withScreen = `{"schema":"gofi-plan/v1","tasks":[
 {"id":"T1","layer":"domain","summary":"serviço","reqs":["REQ-01"],"files":["backend/pedidos/service/"]},
 {"id":"T2","layer":"ui","summary":"tela","reqs":["REQ-01"],"files":["web/src/pedidos/"],"depends":["T1"]}]}`

// The screens are a layer of the plan: their role gets its tasks, and does
// not run again when what the audit refused is the backend's alone (0004,
// O6).
func TestTheScreenIsALayerOfThePlan(t *testing.T) {
	w := layeredWorld(t)
	w.runner.Roles = append(w.runner.Roles, shippedRoles()[4]) // gofi-ui
	w.runner.Facts["change.surface(web)"] = true
	w.agent.steps["plan"] = []step{planned(w.root, withScreen)}
	w.agent.steps["audit"] = []step{auditAt(w.root, "reprovado", "major:eng:pedidos/REQ-01:backend/pedidos/service/service.go"), audit(w.root, "aprovado")}
	if s := w.run(t); s.Outcome != "accepted" {
		t.Fatalf("outcome %s", s.Outcome)
	}
	if got := roles(w.agent, "implement"); got != "gofi-eng gofi-ui gofi-eng" {
		t.Errorf("implementation = %s", got)
	}
	for _, turn := range w.agent.turns {
		if turn.Role != "gofi-ui" {
			continue
		}
		if !strings.Contains(turn.Prompt, "T2 — tela") || strings.Contains(turn.Prompt, "T1 — serviço") {
			t.Errorf("the screen's turn does not carry its tasks alone:\n%s", turn.Prompt)
		}
		if strings.Contains(turn.Prompt, "e os testes do `gofi-test`") {
			t.Errorf("the screen's tests were given to a role that is not dispatched for it:\n%s", turn.Prompt)
		}
	}
}

// A plan that forgot the screens of a change that has them leaves them to
// their role, on every pass, as a run with no plan does.
func TestAPlanWithNoScreenTaskStillDispatchesTheScreen(t *testing.T) {
	w := layeredWorld(t)
	w.runner.Roles = append(w.runner.Roles, shippedRoles()[4]) // gofi-ui
	w.runner.Facts["change.surface(web)"] = true
	w.agent.steps["audit"] = []step{audit(w.root, "aprovado")}
	if s := w.run(t); s.Outcome != "accepted" {
		t.Fatalf("outcome %s", s.Outcome)
	}
	if got := roles(w.agent, "implement"); got != "gofi-eng-data gofi-eng gofi-eng-api gofi-ui" {
		t.Errorf("implementation = %s", got)
	}
}

// The skills gofi ships keep their laws and their workflow in what a turn of
// the loop gets, and the three that a person also conducts in a session —
// the implementation, the audit, the screen — leave the session's reading
// list out of it: the brief says what to read (0004, O2).
func TestTheShippedSkillsKeepTheirLawsInTheCore(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "ai", "skills")
	roles, problems := role.Load(dir)
	for _, p := range problems {
		t.Error(p)
	}
	split := map[string]bool{"gofi-eng": true, "gofi-qa": true, "gofi-ui": true}
	for _, rl := range roles {
		if !rl.Contract.Internal() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, rl.Name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		whole := strings.TrimSpace(withoutFrontmatter(string(data)))
		core := roleCore(whole)
		for _, sec := range sections(whole, "## ") {
			head, _, _ := strings.Cut(sec, "\n")
			if head = strings.TrimSpace(head); head != SessionHeading && !strings.Contains(core, head) {
				t.Errorf("%s: the core lost %q", rl.Name, head)
			}
		}
		if strings.Contains(core, SessionHeading) {
			t.Errorf("%s: the core carries the session's section", rl.Name)
		}
		if !split[rl.Name] {
			continue
		}
		if !strings.Contains(whole, "\n"+SessionHeading+"\n") {
			t.Errorf("%s has no %q section", rl.Name, SessionHeading)
		}
		for _, session := range []string{"Convenção de leitura dos agents", "memory/project.md` —"} {
			if strings.Contains(core, session) {
				t.Errorf("%s: the core still carries the session's reading (%q)", rl.Name, session)
			}
		}
		for _, law := range []string{"## Identidade", "## Workflow"} {
			if !strings.Contains(core, law) {
				t.Errorf("%s: the core lacks %s", rl.Name, law)
			}
		}
	}
}
