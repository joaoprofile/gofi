package surface

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// On a Go backend the sensors are the Go pack's — build, vet, go test -json
// — each reading its own report; loop.sensors wins a stage it names.
func TestTheSensorsComeFromTheLanguagePack(t *testing.T) {
	cfg := &config.GofiConfig{Backend: &config.Backend{Language: config.LanguageGo, Path: "backend"},
		Test: config.DefaultTestSection(config.LanguageGo, "backend")}
	got, err := projectCommands(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got["build"].Run != "go -C backend build ./..." || got["test"].Run != "go -C backend test -json ./..." ||
		got["test"].Format != pack.FormatGoTestJSON || got["static"].Run != "go -C backend vet ./..." {
		t.Errorf("sensors = %+v", got)
	}
	cfg.Loop = &config.Loop{Sensors: map[string]config.Sensor{"build": {Run: "make build"}}}
	if got, _ := projectCommands(cfg); got["build"].Run != "make build" || got["build"].Format != pack.FormatLines {
		t.Errorf("loop.sensors did not win: %+v", got)
	}
}

// An optional stage (S7) names a tool that writes a report — a security
// scan in SARIF —, and a format no sensor reads is refused.
func TestAnOptionalStageNamesItsReport(t *testing.T) {
	cfg := &config.GofiConfig{Backend: &config.Backend{Language: config.LanguageGo, Path: "backend"},
		Test: config.DefaultTestSection(config.LanguageGo, "backend")}
	cfg.Loop = &config.Loop{Sensors: map[string]config.Sensor{
		"security": {Run: "horusec start -p {src} -o sarif -O out.sarif", Format: pack.FormatSARIF, Report: "out.sarif"}}}
	got, err := projectCommands(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if c := got["security"]; c.Run != "horusec start -p backend -o sarif -O out.sarif" || c.Format != pack.FormatSARIF || c.Report != "out.sarif" {
		t.Errorf("security = %+v", c)
	}
	if _, set := got["coverage"]; set {
		t.Error("coverage has a command though none was named")
	}
	cfg.Loop.Sensors["coverage"] = config.Sensor{Run: "make cover", Format: "cobertura"}
	if _, err := projectCommands(cfg); err == nil || !strings.Contains(err.Error(), "loop.sensors.coverage") {
		t.Errorf("err = %v", err)
	}
}

func webProject(t *testing.T) (string, *config.GofiConfig) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "frontend/package.json"), `{"scripts":{"tsc":"tsc --noEmit","lint":"eslint .","test":"jest"}}`)
	writeFile(t, filepath.Join(root, "frontend/yarn.lock"), "")
	cfg := &config.GofiConfig{
		Backend:  &config.Backend{Language: "go", Path: "backend"},
		Frontend: &config.UISurface{Framework: "react", Path: "frontend", Testing: "jest"},
	}
	return root, cfg
}

// A change of .tsx files only was sensed by go build ./... of the whole
// backend, for minutes, and its own code never checked. A web change is
// sensed by the web surface's own scripts, in its folder.
func TestAWebChangeIsSensedByTheWebSurfaceNotTheBackend(t *testing.T) {
	root, cfg := webProject(t)
	cmds, err := Commands(cfg, root, []string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	for stage, c := range cmds {
		if strings.Contains(c.Run, "go -C") {
			t.Errorf("%s runs the backend's %q for a web change", stage, c.Run)
		}
	}
	want := map[string]string{
		"build:frontend":  "cd frontend && yarn run tsc",
		"static:frontend": "cd frontend && yarn run lint",
		"test:frontend":   "cd frontend && CI=true yarn run test",
	}
	for stage, run := range want {
		if cmds[stage].Run != run {
			t.Errorf("%s = %q, want %q", stage, cmds[stage].Run, run)
		}
	}
	for _, stage := range []string{"build", "static", "test"} {
		if c, ok := cmds[stage]; ok {
			t.Errorf("a web change still has the backend's %s: %q", stage, c.Run)
		}
	}
}

// A change of an API and a screen was built twice in one command, which lost
// where each error was, and tested on the backend alone: the screen's tests
// never ran. Each surface has its own command of each stage, read in its own
// format (0004, O7).
func TestAChangeOfBothSurfacesIsSensedOnBoth(t *testing.T) {
	root, cfg := webProject(t)
	cmds, err := Commands(cfg, root, []string{"backend", "web"})
	if err != nil {
		t.Fatal(err)
	}
	for stage, in := range map[string]string{
		"build": "go -C backend build", "test": "go -C backend test",
		"build:frontend": "yarn run tsc", "static:frontend": "yarn run lint", "test:frontend": "yarn run test",
	} {
		if !strings.Contains(cmds[stage].Run, in) {
			t.Errorf("%s = %q, want %q in it", stage, cmds[stage].Run, in)
		}
	}
	if strings.Contains(cmds["build"].Run, "yarn") {
		t.Errorf("the two builds are one command again: %q", cmds["build"].Run)
	}
	// The type check says where: its errors are placed, not a bare exit.
	if f := cmds["build:frontend"].Format; f != pack.FormatLines {
		t.Errorf("the screen's build is read as %q", f)
	}
	be, _ := Commands(cfg, root, []string{"backend"})
	if !strings.Contains(be["build"].Run, "go -C backend build") || len(be["build:frontend"].Run) != 0 {
		t.Errorf("a backend change = %+v", be)
	}
}

// Every web surface a change can touch is sensed, not the first alone; the
// project's own word for a surface's stage replaces its package.json's, and
// the backend's word is not the screen's.
func TestEverySurfaceOfAChangeHasItsSensors(t *testing.T) {
	root, cfg := webProject(t)
	writeFile(t, filepath.Join(root, "admin/package.json"), `{"scripts":{"typecheck":"tsc --noEmit","test":"vitest"}}`)
	cfg.Surfaces = map[string]*config.UISurface{"admin": {Framework: "react", Path: "admin", Testing: "vitest"}}
	cfg.Mobile = &config.UISurface{Framework: "react-native", Path: "app"}
	cfg.Loop = &config.Loop{Sensors: map[string]config.Sensor{
		"test":          {Run: "go -C {src} test ./... -race"},
		"test:frontend": {Run: "cd {src} && yarn vitest run --reporter=junit --outputFile=.junit.xml", Format: pack.FormatJUnit, Report: "{src}/.junit.xml"},
		"test:mobile":   {Run: "cd {src} && yarn test"},
	}}
	cmds, err := Commands(cfg, root, []string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	if got := cmds["build:admin"].Run; got != "cd admin && npm run typecheck" {
		t.Errorf("the second web surface is not built: %q", got)
	}
	if got := cmds["test:admin"].Run; got != "cd admin && npx --no-install vitest run" {
		t.Errorf("test:admin = %q", got)
	}
	if c := cmds["test:frontend"]; c.Run != "cd frontend && yarn vitest run --reporter=junit --outputFile=.junit.xml" || c.Report != "frontend/.junit.xml" || c.Format != pack.FormatJUnit {
		t.Errorf("the project's word for the surface = %+v", c)
	}
	if _, ok := cmds["test"]; ok {
		t.Errorf("the backend's test runs for a change of a screen: %q", cmds["test"].Run)
	}
	if _, ok := cmds["test:mobile"]; ok {
		t.Error("a surface the change does not touch is sensed")
	}
	// With no backend, the stage alone is the surface's, as it always was.
	cfg.Backend, cfg.Surfaces, cfg.Mobile = nil, nil, nil
	cfg.Loop.Sensors = map[string]config.Sensor{"test": {Run: "cd {src} && yarn test:ci"}}
	only, err := Commands(cfg, root, []string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	if only["test"].Run != "cd frontend && yarn test:ci" || only["test:frontend"].Run != "" || only["build:frontend"].Run == "" {
		t.Errorf("a project of one screen = %+v", only)
	}
}

// The tsconfig a Vite template makes only points at two others: tsc on it
// checked nothing, and a screen with a type error passed its build.
func TestATsconfigThatOnlyReferencesOthersIsCheckedThroughThem(t *testing.T) {
	root, cfg := webProject(t)
	writeFile(t, filepath.Join(root, "frontend/package.json"), `{"scripts":{"build":"tsc -b && vite build"}}`)
	build := func(tsconfig string) string {
		t.Helper()
		writeFile(t, filepath.Join(root, "frontend/tsconfig.json"), tsconfig)
		cmds, err := Commands(cfg, root, []string{"web"})
		if err != nil {
			t.Fatal(err)
		}
		return cmds["build:frontend"].Run
	}
	const tsc = "npx --no-install tsc --noEmit --pretty false"
	got := build("{\n  // the solution\n  \"files\": [],\n  \"references\": [{\"path\": \"./tsconfig.app.json\"}, {\"path\": \"./tsconfig.node.json\"},],\n}")
	if want := "cd frontend && " + tsc + ` -p "./tsconfig.app.json" && ` + tsc + ` -p "./tsconfig.node.json"`; got != want {
		t.Errorf("build = %q, want %q", got, want)
	}
	// One with files of its own is checked as it is.
	if got := build(`{"include":["src"],"references":[{"path":"./tsconfig.node.json"}]}`); got != "cd frontend && "+tsc {
		t.Errorf("build = %q", got)
	}
}

// A worktree had no node_modules: every check of the web surface failed on
// a missing tool, not on the change. The surface's dependencies are linked.
func TestTheUIDependenciesAreLinkedIntoTheWorktree(t *testing.T) {
	root, cfg := webProject(t)
	if err := os.MkdirAll(filepath.Join(root, "frontend/node_modules/jest"), 0o755); err != nil {
		t.Fatal(err)
	}
	deps := DependencyDirs(cfg, root)
	if len(deps) != 1 || deps[0] != "frontend/node_modules" {
		t.Fatalf("dependencies = %v", deps)
	}
}
