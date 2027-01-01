package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/delivery"
	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// gofi run is the one entry: on a change not approved it reviews it and
// stops for the person, and the same command, once they approved, delivers
// it — the review not paid twice, the seal committed by gofi, not by hand.
func TestOneCommandTakesAChangeFromReviewToDelivery(t *testing.T) {
	root := committedChangeProject(t, "true")
	design := filepath.Join(root, "specs/pedidos/changes/criar-pedidos/design.md")
	writeFile(t, design, readFile(t, design)+"\n## Decisões\n\nOutra.\n")
	var prompts []string
	runPorts.open = func(dir string) engine.Session { return fakeSession{root: dir, prompts: &prompts} }

	head := gitIn(t, root, "rev-parse", "HEAD")
	out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree")
	if err == nil || !strings.Contains(err.Error(), "gofi change approve criar-pedidos") {
		t.Fatalf("not approved: %v\n%s", err, out)
	}
	if len(prompts) != 1 || !isRole(prompts[0], "gofi-spec-review") {
		t.Fatalf("%d turns before the approval", len(prompts))
	}
	if gitIn(t, root, "rev-parse", "HEAD") != head {
		t.Error("a change not approved was committed")
	}

	if out, err := execCmd(newChangeCmd, "approve", "criar-pedidos"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = execCmd(newRunCmd, "criar-pedidos", "--worktree")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, p := range prompts[1:] {
		if isRole(p, "gofi-spec-review") {
			t.Error("reviewed twice")
		}
	}
	if log := gitIn(t, root, "log", "--format=%s", head+".."); log != "feat(pedidos): criar-pedidos\ndocs(specs): approve criar-pedidos" {
		t.Errorf("log:\n%s\n%s", log, out)
	}
}

// Side by side, the runs of a batch start from one commit made before them;
// a change not approved is in none.
func TestABatchCommitsWhatWasApprovedOnce(t *testing.T) {
	root := committedChangeProject(t, "true")
	change(t, root, "a", "")
	change(t, root, "b", "")
	change(t, root, "draft", "")
	for _, id := range []string{"a", "b"} {
		if out, err := execCmd(newChangeCmd, "approve", id); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	t.Cleanup(func() { runPorts.Start = nil })
	runPorts.Start = func(_ context.Context, root string, j delivery.Job, _ delivery.BatchOptions, _ io.Writer) (*loop.State, error) {
		s := &loop.State{Schema: loop.StateSchema, Run: j.Run, Change: j.Change, Outcome: "accepted"}
		return s, loop.SaveState(root, s)
	}
	if out, err := execCmd(newRunCmd, "--all", "--parallel", "2"); err == nil {
		t.Errorf("the draft was delivered:\n%s", out)
	}
	if log := gitIn(t, root, "log", "--format=%s"); log != "docs(specs): approve a, b, criar-pedidos\ninit" {
		t.Errorf("log:\n%s", log)
	}
	if left := gitIn(t, root, "status", "--porcelain", "--untracked-files=all", "specs"); strings.Contains(left, "specs/a/") || !strings.Contains(left, "specs/draft/") {
		t.Errorf("left uncommitted:\n%s", left)
	}
}
