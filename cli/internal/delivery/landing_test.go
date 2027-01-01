package delivery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// Installed in the worktree only, an approved dependency is missing from
// the project: what lands says so.
func TestAnApprovedDependencyTheProjectLacks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "node_modules/hoisted/package.json"), "{}")
	writeFile(t, filepath.Join(root, "frontend/node_modules/@s/here/package.json"), "{}")
	dep := func(name string, state string) loop.Dependency {
		return loop.Dependency{Manifest: "frontend/package.json", Name: name, State: state}
	}
	got := notInstalled(root, []loop.Dependency{dep("hoisted", ""), dep("@s/here", ""), dep("missing", ""), dep("refused", loop.DepRefused)})
	if len(got) != 1 || !strings.Contains(got[0], "missing") || !strings.Contains(got[0], "frontend/package.json") {
		t.Errorf("not installed: %v", got)
	}
}

// A conflict the person solved by hand stops being shown as one once the
// base holds the branch; one still open stays.
func TestALandingDoneByHandIsRecognised(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "a")
	git("branch", "gofi/done")
	git("switch", "--quiet", "-c", "gofi/open")
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "b")
	git("switch", "--quiet", "main")
	save := func(run, branch string) {
		if err := os.MkdirAll(loop.Dir(root, run), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := loop.SaveState(root, &loop.State{Schema: loop.StateSchema, Run: run, Change: run, Outcome: "accepted",
			Landing: loop.LandingConflict, Base: "main", Branch: branch, Taken: map[string]int{}}); err != nil {
			t.Fatal(err)
		}
	}
	save("r-1", "gofi/done")
	save("r-2", "gofi/open")
	SettleLandings(context.Background(), root)
	if s, _ := loop.LoadState(root, "r-1"); s.Landing != loop.LandingDone {
		t.Errorf("landed by hand: %s", s.Landing)
	}
	if s, _ := loop.LoadState(root, "r-2"); s.Landing != loop.LandingConflict {
		t.Errorf("still open: %s", s.Landing)
	}
}
