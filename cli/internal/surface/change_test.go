package surface

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/contract"
)

func TestWhatEachSideIsAndReads(t *testing.T) {
	_, cfg := webProject(t)
	parts, err := TreeOf(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !parts.Forkable() {
		t.Error("two folders are two sides")
	}
	if parts[:1].Forkable() {
		t.Error("one surface is one side")
	}
	same := slices.Clone(parts)
	for i := range same {
		same[i].Dir = "."
	}
	if same.Forkable() {
		t.Error("surfaces in one folder cannot be told apart")
	}
	of := parts.KindOf
	if of("backend/a.go") != Backend || of("frontend/a.tsx") != Web || of("README.md") != "" {
		t.Errorf("kinds %q %q %q", of("backend/a.go"), of("frontend/a.tsx"), of("README.md"))
	}
	all := []string{"backend", "web"}
	for side, want := range map[string][]string{"": all, "backend": {"backend"}, "ui": {"web"}} {
		if got := Side(all, side); !slices.Equal(got, want) {
			t.Errorf("side %q senses %v", side, got)
		}
	}

	// The Go commands do not read the screens; a command of the project's
	// own may, and so may a Node backend's.
	if out := LeavesOut(cfg); !slices.Equal(out["test"], []string{"frontend"}) || !slices.Equal(out["build"], []string{"frontend"}) {
		t.Errorf("leaves out %v", out)
	}
	cfg.Backend.Language = "nodejs"
	if out := LeavesOut(cfg); len(out) != 0 {
		t.Errorf("a Node backend leaves out %v", out)
	}
}

// A change's surfaces are what its proposal declares; declaring none, the
// project's backend. In a project with more than one surface, saying nothing
// is warned about.
func TestAChangeTouchesTheSurfacesItDeclares(t *testing.T) {
	root := t.TempDir()
	proposal := func(id, extra string) {
		writeFile(t, filepath.Join(root, "specs", "loja", "changes", id, "proposal.md"),
			"---\ntipo: mudanca\nformato: 3\ncontextos: [loja]\nversao: \"1.0\"\nstatus: proposto\n"+extra+"keywords: [x]\n---\n# M\n")
	}
	proposal("telas", "superficies: [web]\n")
	proposal("calado", "")
	cfg := &config.GofiConfig{Backend: &config.Backend{Language: "go", Path: "backend"},
		Frontend: &config.UISurface{Framework: "react", Path: "web"}}

	if got, err := Touched(cfg, root, "telas"); err != nil || !slices.Equal(got, []string{Web}) {
		t.Errorf("declared: %v, %v", got, err)
	}
	if got, _ := Touched(cfg, root, "calado"); !slices.Equal(got, []string{Backend}) {
		t.Errorf("undeclared: %v", got)
	}
	all, _ := contract.Docs(root)
	found := Findings(cfg, all, all)
	if len(found) != 1 || !strings.Contains(found[0].Path, "calado") || !found[0].Error {
		t.Errorf("findings = %+v", found)
	}
	cfg.Frontend = nil
	if got := Findings(cfg, all, all); len(got) != 0 {
		t.Errorf("a one-surface project was refused: %+v", got)
	}
}

// A change that touches a screen says in its design what the screen is: with
// no Interface section it is not approved. One sealed before the rule still
// runs, and is only warned about (0004, O5).
func TestAChangeOfAScreenSaysItsInterface(t *testing.T) {
	root := t.TempDir()
	backend := &config.Backend{Language: config.LanguageGo, Module: "example.com/loja", Path: "backend"}
	cfg := &config.GofiConfig{
		Version: config.CurrentVersion,
		Project: config.Project{Name: "loja", Root: root},
		AI:      config.AI{Host: config.AIHostClaudeVSCode, Model: config.ModelOpus5},
		Sources: config.Sources{Agents: config.DefaultAgentsRef},
		Backend: backend,
		Test:    config.DefaultTestSection(config.LanguageGo, backend.Path),
	}
	cfg.Frontend = &config.UISurface{Framework: config.FrameworkReact, Path: "web"}
	if err := config.Save(filepath.Join(root, config.FileName), cfg); err != nil {
		t.Fatal(err)
	}
	change := func(id, surfaces, design string) {
		dir := filepath.Join(root, "specs", "loja", "changes", id)
		writeFile(t, filepath.Join(dir, "proposal.md"),
			"---\ntipo: mudanca\nformato: 3\ncontextos: [loja]\nversao: \"1.0\"\nstatus: proposto\nsuperficies: ["+surfaces+"]\nkeywords: [x]\n---\n# M\n")
		if design != "" {
			writeFile(t, filepath.Join(dir, "design.md"),
				"---\ntipo: design\nformato: 3\nmudanca: "+id+"\nversao: \"1.0\"\nstatus: proposto\nkeywords: [x]\n---\n# Design\n\n"+design)
		}
	}
	change("tela", "backend, web", "## Abordagem\n\nUma tela.\n\n```md\n## Interface\n```\n")
	change("tela-dita", "web", "## Abordagem\n\nUma tela.\n\n## Interface\n\n- `/pedidos`\n")
	change("api", "backend", "## Abordagem\n\nUma rota.\n")
	change("copia", "web", "")
	all, _ := contract.Docs(root)
	found := Findings(cfg, all, all)
	if len(found) != 1 || !found[0].Error || !strings.Contains(found[0].Path, "changes/tela/design.md") || !strings.Contains(found[0].Message, "## Interface") {
		t.Fatalf("findings = %+v", found)
	}
	// What blocks an approval is read against the project at the root.
	if got := Blocking(root, all, all); len(got) != 1 {
		t.Errorf("blocking = %+v", got)
	}
	if got := Blocking(t.TempDir(), all, all); len(got) != 0 {
		t.Errorf("a tree with no .gofi.yaml blocks: %+v", got)
	}
}
