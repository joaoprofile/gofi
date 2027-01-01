package delivery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/role"
	"github.com/joaoprofile/gofi/cli/internal/surface"
)

func commitAll(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// fakeTool puts a package manager on the PATH that runs script.
func fakeTool(t *testing.T, name, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// What is new is read against the commit: a package added, or asked for in
// another version — not one moved between groups, nor a manifest that does
// not parse.
func TestADependencyIsNewAgainstTheCommit(t *testing.T) {
	root := t.TempDir()
	cfg := &config.GofiConfig{Backend: &config.Backend{Language: "go", Path: "backend"}, Frontend: &config.UISurface{Framework: "react", Path: "frontend"}}
	manifest := filepath.Join(root, "frontend/package.json")
	writeFile(t, manifest, `{"dependencies":{"react":"^18.0.0","zod":"3.0.0"},"devDependencies":{"vitest":"1.0.0"}}`)
	deps := nodeDependencies{work: root, manifests: surface.Manifests(cfg)}
	if got := deps.Added(context.Background()); got != nil {
		t.Errorf("with no commit: %+v", got)
	}
	commitAll(t, root)
	if got := deps.Added(context.Background()); len(got) != 0 {
		t.Errorf("nothing added: %+v", got)
	}
	writeFile(t, manifest, `{"scripts":{"x":"y"},"dependencies":{"react":"^19.0.0","vitest":"1.0.0"},"devDependencies":{"recharts":"^2.1.0"}}`)
	got := deps.Added(context.Background())
	if len(got) != 2 || got[0].String() != "react@^19.0.0" || got[1].String() != "recharts@^2.1.0" || got[1].Layer != role.LayerUI || got[1].Manifest != "frontend/package.json" {
		t.Errorf("added = %+v", got)
	}
	writeFile(t, filepath.Join(root, "frontend/node_modules/react/package.json"), "{}")
	if got := deps.missing(context.Background()); len(got) != 1 || got[0] != "recharts@^2.1.0" {
		t.Errorf("missing = %v", got)
	}
	writeFile(t, manifest, `{"dependencies":`)
	if got := deps.Added(context.Background()); len(got) != 0 {
		t.Errorf("a broken manifest: %+v", got)
	}
}

// In a worktree, node_modules is a link to the project's: the install never
// writes through it. One that fails puts the link back.
func TestAnInstallInAWorktreeLeavesTheProjectsFolderAlone(t *testing.T) {
	project, work := t.TempDir(), t.TempDir()
	mods := filepath.Join(project, "frontend/node_modules")
	writeFile(t, filepath.Join(mods, "react/package.json"), "{}")
	writeFile(t, filepath.Join(work, "frontend/package.json"), "{}")
	writeFile(t, filepath.Join(work, "frontend/package-lock.json"), "{}")
	link := filepath.Join(work, "frontend/node_modules")
	if err := os.Symlink(mods, link); err != nil {
		t.Skip(err)
	}
	deps := nodeDependencies{work: work, links: []string{"frontend/node_modules"}}

	fakeTool(t, "npm", `mkdir -p node_modules/half; echo "npm error 404 recharts" >&2; exit 1`)
	res := deps.Install(context.Background(), "frontend/package.json")
	if len(res.Failed) != 1 || res.Failed[0] != loop.StageDependencies || res.Findings[0].File != "frontend/package.json" || !strings.Contains(res.Findings[0].Message, "404 recharts") {
		t.Errorf("failed install = %+v", res)
	}
	if target, err := os.Readlink(link); err != nil || target != mods {
		t.Errorf("the link is not back: %q, %v", target, err)
	}

	fakeTool(t, "npm", `mkdir -p node_modules/recharts; echo "$@" > args`)
	if res := deps.Install(context.Background(), "frontend/package.json"); len(res.Failed) != 0 {
		t.Fatalf("install = %+v", res)
	}
	if _, err := os.Readlink(link); err == nil || !fileExists(filepath.Join(link, "recharts")) {
		t.Error("the worktree has no node_modules of its own")
	}
	if fileExists(filepath.Join(mods, "recharts")) || fileExists(filepath.Join(mods, "half")) || !fileExists(filepath.Join(mods, "react")) {
		t.Error("the project's node_modules changed")
	}
	if args, _ := os.ReadFile(filepath.Join(work, "frontend/args")); !strings.Contains(string(args), "--ignore-scripts") {
		t.Errorf("the install scripts are on: %s", args)
	}
}

// The package manager is the lockfile's, in the folder or in the workspace
// above it; every one installs with the scripts off.
func TestTheInstallerIsTheLockfiles(t *testing.T) {
	for _, c := range []struct {
		files         []string
		command, root string
	}{
		{nil, "npm install --ignore-scripts --no-audit --no-fund --no-package-lock", "apps/web"},
		{[]string{"apps/web/package-lock.json"}, "npm install --ignore-scripts --no-audit --no-fund", "apps/web"},
		{[]string{"pnpm-lock.yaml"}, "pnpm install --ignore-scripts --no-frozen-lockfile", "."},
		{[]string{"apps/web/yarn.lock", "pnpm-lock.yaml"}, "yarn install --ignore-scripts --non-interactive", "apps/web"},
		{[]string{"yarn.lock", ".yarnrc.yml"}, "yarn install --no-immutable --mode=skip-build", "."},
	} {
		work := t.TempDir()
		for _, f := range c.files {
			writeFile(t, filepath.Join(work, f), "")
		}
		if command, root := (nodeDependencies{work: work}).installer("apps/web"); command != c.command || root != c.root {
			t.Errorf("%v: %q in %q", c.files, command, root)
		}
	}
}
