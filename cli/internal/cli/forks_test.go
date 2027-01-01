package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/surface"
	"github.com/joaoprofile/gofi/cli/internal/worktree"
)

// actingSession does what act says in the tree it works on, by role.
type actingSession struct {
	fakeSession
	act func(dir, prompt string)
}

func (a actingSession) Send(ctx context.Context, t engine.Turn) (<-chan engine.Event, error) {
	a.act(a.root, t.Prompt)
	return a.fakeSession.Send(ctx, t)
}

// acting opens sessions that may run at once: each keeps its own prompts.
func acting(act func(dir, prompt string)) {
	runPorts.open = func(dir string) engine.Session {
		return actingSession{fakeSession{root: dir, prompts: new([]string)}, act}
	}
}

// fullStackProject is a committed project with an API and a screen, and an
// approved change of both whose design says what the screen consumes.
func fullStackProject(t *testing.T, loopExtra string) string {
	t.Helper()
	root := committedChangeProject(t, "true")
	cfg := filepath.Join(root, ".gofi.yaml")
	writeFile(t, cfg, readFile(t, cfg)+"    \"build:frontend\": \"true\"\n    \"static:frontend\": \"true\"\n    \"test:frontend\": \"true\"\n"+loopExtra+"frontend:\n  framework: react\n  path: frontend\n")
	writeFile(t, filepath.Join(root, "frontend/package.json"), `{"name":"f"}`)
	writeFile(t, filepath.Join(root, ".claude/memory/pedidos.md"), "# Pedidos\n\n## Estado\n")
	writeFile(t, layout.Roles().Abs(root, "gofi-ui", "contract.yaml"), readFile(t, filepath.Join(shippedSkills, "gofi-ui", "contract.yaml")))
	writeFile(t, layout.Roles().Abs(root, "gofi-ui", "SKILL.md"), "# /gofi-ui\n")
	dir := filepath.Join(root, "specs/pedidos/changes/criar-pedidos")
	proposal := filepath.Join(dir, "proposal.md")
	writeFile(t, proposal, strings.Replace(readFile(t, proposal), "keywords:", "superficies: [backend, web]\nkeywords:", 1))
	writeFile(t, filepath.Join(dir, "design.md"), strings.Replace(minimalDesign("pedidos"), "## Mapa de requisitos", "## Interface\n\n| Tela ou rota | Requisitos | Estados | Componentes | API que consome |\n|---|---|---|---|---|\n| Pedidos — /pedidos | REQ-01 | vazio, erro | Table | GET /pedidos |\n\n## Mapa de requisitos", 1))
	if out, err := execCmd(newChangeCmd, "approve", "criar-pedidos"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "-m", "full stack")
	return root
}

// From the approved change to the base branch: the API and the screen are
// written at the same time, in two trees, and land as one commit; no tree is
// left behind.
func TestAFullStackChangeIsWrittenAtOnceAndLandsWhole(t *testing.T) {
	root := fullStackProject(t, "")
	back, screen := make(chan bool), make(chan bool)
	meet := func(mine, other chan bool) {
		close(mine)
		select {
		case <-other:
		case <-time.After(20 * time.Second):
			t.Error("the other side was not running")
		}
	}
	note := func(dir, line string) {
		p := filepath.Join(dir, ".claude/memory/pedidos.md")
		b, _ := os.ReadFile(p)
		_ = os.WriteFile(p, append(b, "\n- "+line+"\n"...), 0o644)
	}
	var mu sync.Mutex
	dirs := map[string]string{}
	acting(func(dir, prompt string) {
		for _, name := range []string{"gofi-eng", "gofi-ui"} {
			if isRole(prompt, name) {
				mu.Lock()
				dirs[name] = dir
				mu.Unlock()
			}
		}
		switch {
		case isRole(prompt, "gofi-eng"):
			meet(back, screen)
			_ = os.WriteFile(filepath.Join(dir, "src/app/pedidos.go"), []byte("package app\n"), 0o644)
			note(dir, "a API")
		case isRole(prompt, "gofi-ui"):
			meet(screen, back)
			_ = os.WriteFile(filepath.Join(dir, "frontend/Pedidos.tsx"), []byte("export {}\n"), 0o644)
			note(dir, "a tela")
		}
	})
	out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if dirs["gofi-ui"] != dirs["gofi-eng"]+worktree.ForkSuffix {
		t.Errorf("dirs %v", dirs)
	}
	for _, f := range []string{"src/app/pedidos.go", "frontend/Pedidos.tsx"} {
		if gitIn(t, root, "show", "HEAD:"+f) == "" {
			t.Errorf("%s did not land", f)
		}
	}
	if m := gitIn(t, root, "show", "HEAD:.claude/memory/pedidos.md"); !strings.Contains(m, "a API") || !strings.Contains(m, "a tela") {
		t.Errorf("memory:\n%s", m)
	}
	if trees, _ := worktree.Trees(context.Background(), root); len(trees) != 0 {
		t.Errorf("trees left: %+v", trees)
	}
	runs, _ := loop.List(root)
	evs, _ := loop.Events(root, runs[0].State.Run)
	var seen []string
	for _, e := range evs {
		if e.Ev == "fork" || e.Ev == "join" {
			seen = append(seen, e.Ev)
		}
	}
	if strings.Join(seen, " ") != "fork join" {
		t.Errorf("events %v", seen)
	}
}

// loop.implement: serial keeps one writer after another, in one tree.
func TestSerialKeepsOneWriterAfterAnother(t *testing.T) {
	fullStackProject(t, "  implement: serial\n")
	dirs := map[string]string{}
	acting(func(dir, prompt string) {
		for _, name := range []string{"gofi-eng", "gofi-ui"} {
			if isRole(prompt, name) {
				dirs[name] = dir // one at a time: the race detector would say
			}
		}
	})
	if out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if dirs["gofi-ui"] == "" || dirs["gofi-ui"] != dirs["gofi-eng"] {
		t.Errorf("dirs %v", dirs)
	}
}

// Another delivery landed while this one ran, and the two do not build
// together: this one does not land, the base stays as it was, and its branch
// keeps the work.
func TestARunThatBreaksTheMovedBaseDoesNotLand(t *testing.T) {
	root := committedChangeProject(t, "test ! -e src/app/clash.go")
	acting(func(dir, prompt string) {
		switch {
		case isRole(prompt, "gofi-eng"):
			_ = os.WriteFile(filepath.Join(dir, "src/app/mine.go"), []byte("package app\n"), 0o644)
		case isRole(prompt, "gofi-qa"): // past the run's own sensors
			writeFile(t, filepath.Join(root, "src/app/clash.go"), "package app\n")
			gitIn(t, root, "add", "src")
			gitIn(t, root, "commit", "--quiet", "-m", "another delivery")
		}
	})
	out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree")
	if err == nil || !strings.Contains(err.Error(), "build") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "src/app/mine.go")); err == nil || gitIn(t, root, "log", "-1", "--format=%s") != "another delivery" {
		t.Error("the base took a change that breaks it")
	}
	runs, _ := loop.List(root)
	s := runs[0].State
	if s.Landing != loop.LandingConflict || !slices.Equal(s.Recheck, []string{surface.Backend}) {
		t.Errorf("landing %q, recheck %v", s.Landing, s.Recheck)
	}
	if gitIn(t, root, "show", s.Branch+":src/app/mine.go") == "" {
		t.Error("the work is lost")
	}
}

// A slow change holds only what waits for it: what depends on one that
// ended starts beside it.
func TestABatchDoesNotWaitForAWholeLevel(t *testing.T) {
	root := configuredProject(t)
	t.Chdir(root)
	change(t, root, "a", "")
	change(t, root, "b", "a")
	change(t, root, "slow", "")
	for _, id := range []string{"a", "b", "slow"} {
		if out, err := execCmd(newChangeCmd, "approve", id); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	started := make(chan struct{})
	t.Cleanup(func() { runPorts.Start = nil })
	runPorts.Start = func(_ context.Context, root string, j delivery.Job, _ delivery.BatchOptions, _ io.Writer) (*loop.State, error) {
		switch j.Change {
		case "b":
			close(started)
		case "slow":
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Error("b waited for a change it does not depend on")
			}
		}
		s := &loop.State{Schema: loop.StateSchema, Run: j.Run, Change: j.Change, Outcome: "accepted"}
		return s, loop.SaveState(root, s)
	}
	if out, err := execCmd(newRunCmd, "--all", "--parallel", "2"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
