package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/i18n"
	"github.com/joaoprofile/gofi/cli/internal/settings"
	"github.com/joaoprofile/gofi/cli/internal/worktree"

	"github.com/joaoprofile/gofi/cli/internal/toolchain"
)

// TestMain fences the tests in: the search for .gofi.yaml stops at this
// module's folder. The repository's own .gofi.yaml, one level up, names a
// real project elsewhere on the machine, and a command run from the package's
// folder — a test that forgets to change into its temporary project — would
// otherwise find it and write there.
//
// It also reports Claude Code as present: the pipeline refuses to run without
// it, and CI runners don't have it installed. Go and Node keep their real
// probe; a test about a missing Claude Code overrides detectToolchain itself.
func TestMain(m *testing.M) {
	if os.Getenv(envFakeClaude) != "" {
		os.Exit(fakeClaude(os.Args[1:]))
	}
	if module, err := filepath.Abs("../.."); err == nil {
		os.Setenv(EnvCeilingDirs, module)
	}
	// The tests run inside coding agents too: approving in them is the
	// test's, and a test about the agent sets the port itself.
	approvePorts.agent = func() bool { return false }
	approvePorts.tty = func() bool { return false }
	detectToolchain = func(needs toolchain.Needs) toolchain.Preflight {
		needs.Claude = false
		return toolchain.Detect(needs)
	}
	// A run's worktree is made outside its project, in the user's cache: the
	// tests' go to a folder of their own.
	trees, _ := os.MkdirTemp("", "gofi-worktrees-")
	os.Setenv(worktree.EnvDir, trees)
	// And so do their settings: a command read from the root picks up the
	// developer's own gofi.json, and its language, for every test after it.
	own, _ := os.MkdirTemp("", "gofi-settings-")
	os.Setenv(settings.EnvPath, filepath.Join(own, settings.FileName))
	os.Setenv(settings.EnvNoSetup, "1")
	os.Setenv(i18n.EnvLang, "en")
	code := m.Run()
	os.RemoveAll(trees)
	os.RemoveAll(own)
	os.Exit(code)
}

// From the package's folder, no project is found: the fence holds.
func TestTheTestsCannotReachAProjectAboveTheModule(t *testing.T) {
	if _, err := findProjectRoot(); !errors.Is(err, ErrNotInProject) {
		t.Fatalf("found a project from the package folder: %v", err)
	}
}
