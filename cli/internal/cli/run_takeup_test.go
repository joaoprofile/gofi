package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/engine"
	"github.com/joaoprofile/gofi/cli/internal/loop"
)

// exhaustedProject is a project whose change criar-pedidos was run once and
// spent its limits — its build passes only once the marker it returns
// exists —, the work of that run, work.txt, kept on a branch.
func exhaustedProject(t *testing.T, args ...string) (root, marker string, first *loop.State) {
	t.Helper()
	marker = filepath.Join(t.TempDir(), "builds")
	root = committedChangeProject(t, "test -f "+marker)
	var prompts []string
	runPorts.open = func(dir string) engine.Session {
		return writingSession{fakeSession{root: dir, prompts: &prompts}}
	}
	if out, err := execCmd(newRunCmd, append([]string{"criar-pedidos"}, args...)...); err == nil {
		t.Fatalf("a run whose build never passes was accepted:\n%s", out)
	}
	runs, _ := loop.List(root)
	if len(runs) != 1 || runs[0].State.Outcome != "exhausted" || runs[0].State.Kept == "" || runs[0].State.Digest == "" {
		t.Fatalf("the first run: %+v", runs[0].State)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// From here on the agents write nothing: what the tree holds of the
	// work is what was taken up.
	runPorts.open = func(dir string) engine.Session { return fakeSession{root: dir, prompts: &prompts} }
	return root, marker, runs[0].State
}

// last is the newest run of the project.
func last(t *testing.T, root string) *loop.State {
	t.Helper()
	runs, err := loop.List(root)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs: %v, %v", runs, err)
	}
	return runs[0].State
}

func implemented(t *testing.T, root, run string) bool {
	t.Helper()
	agents, _ := loop.Agents(root, run)
	for _, a := range agents {
		if a.Node == "implement" {
			return true
		}
	}
	return false
}

// A change run again after its run spent its limits takes up the work that
// run kept, in a worktree and in the project's tree alike: the run starts at
// the sensors, no implementer is paid again, and what is delivered holds the
// first run's work (0004, §2.5).
func TestAChangeRunAgainTakesUpTheWorkItsLastRunKept(t *testing.T) {
	for name, args := range map[string][]string{"in a worktree": {"--worktree"}, "in the project's tree": nil} {
		t.Run(name, func(t *testing.T) {
			root, _, first := exhaustedProject(t, args...)
			out, err := execCmd(newRunCmd, append([]string{"criar-pedidos"}, args...)...)
			if err != nil {
				t.Fatalf("the second run: %v\n%s", err, out)
			}
			s := last(t, root)
			if s.Run == first.Run || s.Outcome != "accepted" || s.From != first.Run {
				t.Fatalf("the second run: outcome %s, from %q\n%s", s.Outcome, s.From, out)
			}
			if implemented(t, root, s.Run) {
				t.Error("the implementation was paid again")
			}
			evs, _ := loop.Events(root, s.Run)
			if len(evs) == 0 || evs[0].Ev != "run.start" || evs[0].Node != "sense" || !strings.Contains(evs[0].Why, first.Run) {
				t.Errorf("the run's first event: %+v", evs[0])
			}
			if !strings.Contains(out, first.Run) || !strings.Contains(out, first.Kept) {
				t.Errorf("the person is not told what was taken up:\n%s", out)
			}
			if got := gitIn(t, root, "show", "main:work.txt"); got != "half done" {
				t.Errorf("what was delivered does not hold the first run's work: %q", got)
			}
		})
	}
}

// --fresh starts from nothing, as every run did; and so does a change whose
// contract is not the one its last run ran — the work kept is of another
// contract.
func TestKeptWorkIsNotTakenUpWhenAskedOrOfAnotherContract(t *testing.T) {
	t.Run("--fresh", func(t *testing.T) {
		root, _, _ := exhaustedProject(t, "--worktree")
		out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree", "--fresh")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if s := last(t, root); s.From != "" || s.Outcome != "accepted" || !implemented(t, root, s.Run) {
			t.Errorf("outcome %s, from %q, implemented %v", s.Outcome, s.From, implemented(t, root, s.Run))
		}
	})
	t.Run("another contract", func(t *testing.T) {
		root, _, _ := exhaustedProject(t, "--worktree")
		proposal := filepath.Join(root, "specs", "pedidos", "changes", "criar-pedidos", "proposal.md")
		writeFile(t, proposal, strings.Replace(readFile(t, proposal), "REQ-01.", "REQ-01, com o total em centavos.", 1))
		if out, err := execCmd(newChangeCmd, "approve", "criar-pedidos"); err != nil {
			t.Fatalf("approve: %v\n%s", err, out)
		}
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "--quiet", "-m", "contrato")
		out, err := execCmd(newRunCmd, "criar-pedidos", "--worktree")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if s := last(t, root); s.From != "" || !implemented(t, root, s.Run) {
			t.Errorf("from %q, implemented %v", s.From, implemented(t, root, s.Run))
		}
	})
}
